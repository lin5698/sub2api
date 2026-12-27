package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const mediaFilePrefix = "file-sub2-"
const MaxOpenAIMediaUpload int64 = 100 << 20

var upstreamFileID = regexp.MustCompile(`^file[-_][a-zA-Z0-9_-]{1,192}$`)
var ErrMediaProvider = errors.New("upstream media file operation failed")
var ErrMediaNoAccount = errors.New("no available OpenAI account supports this file type")
var ErrMediaUploadFormat = errors.New("expected purpose=user_data and one supported audio or video file")

type OpenAIMediaFileInfo struct {
	ID        string `json:"id"`
	Object    string `json:"object"`
	Bytes     int64  `json:"bytes"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
	Filename  string `json:"filename"`
	Purpose   string `json:"purpose"`
}

type OpenAIMediaFile struct {
	OpenAIMediaFileInfo
	UserID, KeyID, GroupID, AccountID int64
	Origin, UpstreamID, Kind          string
}

// The provider owns the bytes and enforces expiration. Redis only holds the scoped handle until then.
type OpenAIMediaFileCache interface {
	SaveMediaFile(context.Context, *OpenAIMediaFile, time.Duration) error
	LoadMediaFile(context.Context, string) (*OpenAIMediaFile, error)
	DeleteMediaFile(context.Context, string) error
	SaveMediaResponseFiles(context.Context, string, OpenAIMediaResponseFiles, time.Duration) error
	LoadMediaResponseFiles(context.Context, string) (*OpenAIMediaResponseFiles, error)
}

// Upload, inference and deletion have different request IDs. User, key and
// group variables are stable because every file handle is scoped to all three.
func (a *Account) hasStableMediaProject() bool {
	overrides := a.GetHeaderOverrides()
	for _, header := range []string{"openai-project", "openai-organization"} {
		if !walkHeaderOverrideTemplate(overrides[header], func(string) {}, func(name string) bool { return name != HeaderOverrideVarRequestID }) {
			return false
		}
	}
	return true
}

func mediaOrigin(a *Account) string {
	overrides := a.GetHeaderOverrides()
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimRight(a.GetOpenAIBaseURL(), "/"), a.GetCredential("project_id"), a.GetOpenAIProtocolAPIKey(),
		overrides["openai-project"], overrides["openai-organization"],
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func OpenAIMediaPinned(ctx context.Context) bool {
	m, _ := ctx.Value(openAIMediaKey{}).(openAIMediaRequirement)
	return m.accountID != 0
}

func (s *OpenAIGatewayService) OpenAIMediaFile(ctx context.Context, key *APIKey, id string) (*OpenAIMediaFile, error) {
	f, _, err := s.lookupOpenAIMediaFile(ctx, key, id)
	return f, err
}

// Deletion must invalidate the same cache that verified the file owner.
func (s *OpenAIGatewayService) lookupOpenAIMediaFile(ctx context.Context, key *APIKey, id string) (*OpenAIMediaFile, OpenAIMediaFileCache, error) {
	if !strings.HasPrefix(id, mediaFilePrefix) || len(id) != len(mediaFilePrefix)+36 {
		return nil, nil, ErrMediaFileNotFound
	}
	cache, ok := s.cache.(OpenAIMediaFileCache)
	if !ok {
		return nil, nil, ErrMediaStorage
	}
	f, err := cache.LoadMediaFile(ctx, id)
	if err != nil {
		return nil, nil, ErrMediaStorage
	}
	if f == nil || f.UserID != key.UserID || f.KeyID != key.ID || f.GroupID != derefGroupID(key.GroupID) || f.ExpiresAt <= time.Now().Unix() {
		return nil, nil, ErrMediaFileNotFound
	}
	return f, cache, nil
}

// Send a bounded multipart stream using the client's temporary file; no second copy of the video.
func mediaMultipart(file io.Reader, size int64, name, contentType string, expires int64) (io.Reader, string, int64, error) {
	var header bytes.Buffer
	w := multipart.NewWriter(&header)
	if err := w.WriteField("purpose", "user_data"); err != nil {
		return nil, "", 0, err
	}
	if expires > 0 {
		if err := w.WriteField("expires_after[anchor]", "created_at"); err != nil {
			return nil, "", 0, err
		}
		if err := w.WriteField("expires_after[seconds]", strconv.FormatInt(expires, 10)); err != nil {
			return nil, "", 0, err
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf("form-data; name=\"file\"; filename=\"upload%s\"", strings.ToLower(filepath.Ext(name))))
	h.Set("Content-Type", contentType)
	if _, err := w.CreatePart(h); err != nil {
		return nil, "", 0, err
	}
	start := header.Len()
	if err := w.Close(); err != nil {
		return nil, "", 0, err
	}
	b := header.Bytes()
	return io.MultiReader(bytes.NewReader(b[:start]), file, bytes.NewReader(b[start:])), w.FormDataContentType(), size + int64(len(b)), nil
}

func (s *OpenAIGatewayService) mediaFileRequest(ctx context.Context, a *Account, method, id string, body io.Reader, mime string, size int64) ([]byte, error) {
	base, err := s.validateUpstreamBaseURL(a.GetOpenAIBaseURL())
	if err != nil {
		return nil, ErrMediaProvider
	}
	endpoint := buildOpenAIEndpointURL(base, "/v1/files")
	if id != "" {
		if !upstreamFileID.MatchString(id) {
			return nil, ErrMediaProvider
		}
		endpoint += "/" + id
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, ErrMediaProvider
	}
	token, _, err := s.GetAccessToken(ctx, a)
	if err != nil {
		return nil, ErrMediaProvider
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if mime != "" {
		req.Header.Set("Content-Type", mime)
		req.ContentLength = size
	}
	a.ApplyHeaderOverrides(ctx, req.Header)
	resp, err := s.httpUpstream.Do(req, resolveAccountProxyURL(a), a.ID, a.Concurrency)
	if err != nil {
		return nil, ErrMediaProvider
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, ErrMediaProvider
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, ErrMediaProvider
	}
	if method == http.MethodDelete && resp.StatusCode != http.StatusNoContent {
		var deleted struct {
			ID      string
			Deleted bool
		}
		if json.Unmarshal(data, &deleted) != nil || !deleted.Deleted || deleted.ID != id {
			return nil, ErrMediaProvider
		}
	}
	return data, nil
}

// Use the public model for group admission and pricing, then schedule its mapped target.
func (s *OpenAIGatewayService) SelectOpenAIMediaUpload(ctx context.Context, key *APIKey, kind, model string) (*AccountSelectionResult, error) {
	if key.Group == nil || key.Group.Platform != PlatformOpenAI || (key.Group.ModelAllowlistEnabled() && !key.Group.ModelAllowlist.Allows(model)) {
		return nil, ErrMediaNoAccount
	}
	req := InflightEstimateRequest{Kind: InflightEstimateToken, Model: model}
	prepared, prices, err := s.PrepareRequestBilling(ctx, key, req)
	if err != nil {
		return nil, err
	}
	if err = s.ValidateRequestPricing(prepared, key, req); err != nil {
		return nil, err
	}
	mapping, err := prices.MappingFor(derefGroupID(key.GroupID))
	if err != nil {
		return nil, err
	}
	if mapping.Mapped {
		model = mapping.MappedModel
	}
	prepared = WithOpenAIForwardModel(prepared, model, false)
	prepared = context.WithValue(prepared, openAIMediaKey{}, openAIMediaRequirement{hosted: kind == "video", audioFile: kind == "audio"})
	sel, _, err := s.SelectAccountWithSchedulerForCapability(prepared, key.GroupID, "", "", model, nil, OpenAIUpstreamTransportHTTPSSE, OpenAIEndpointCapabilityResponses, false, false, true)
	if errors.Is(err, ErrNoAvailableAccounts) || (err == nil && (sel == nil || sel.Account == nil)) {
		return nil, ErrMediaNoAccount
	}
	return sel, err
}

func (s *OpenAIGatewayService) UploadOpenAIMedia(ctx context.Context, key *APIKey, a *Account, f *multipart.FileHeader, kind, contentType string, expires int64) (*OpenAIMediaFileInfo, error) {
	cache, ok := s.cache.(OpenAIMediaFileCache)
	if !ok {
		return nil, ErrMediaStorage
	}
	file, err := f.Open()
	if err != nil {
		return nil, ErrMediaStorage
	}
	defer func() { _ = file.Close() }()
	info, err := s.uploadOpenAIProviderMedia(ctx, a, file, f.Size, f.Filename, contentType, expires)
	if err != nil {
		return nil, err
	}
	upstream := info.ID
	info.ID = mediaFilePrefix + uuid.NewString()
	info.Object = "file"
	info.Filename = f.Filename
	record := &OpenAIMediaFile{OpenAIMediaFileInfo: *info, UserID: key.UserID, KeyID: key.ID, GroupID: derefGroupID(key.GroupID), AccountID: a.ID, Origin: mediaOrigin(a), UpstreamID: upstream, Kind: kind}
	if err := cache.SaveMediaFile(ctx, record, time.Until(time.Unix(info.ExpiresAt, 0))); err != nil {
		s.discardOpenAIProviderMedia(ctx, a, upstream)
		return nil, ErrMediaStorage
	}
	return info, nil
}

// Admin probes and user uploads use the same upstream request and receipt checks.
func (s *OpenAIGatewayService) uploadOpenAIProviderMedia(ctx context.Context, a *Account, file io.Reader, size int64, name, contentType string, expires int64) (*OpenAIMediaFileInfo, error) {
	if !a.hasStableMediaProject() {
		return nil, ErrMediaNoAccount
	}
	// The official API keeps user_data indefinitely by default. Compatible services may enforce a shorter fixed TTL.
	if expires == 0 && isOfficialOpenAIModelsBaseURL(a.GetOpenAIBaseURL()) {
		expires = 86400
	}
	data, mime, bodySize, err := mediaMultipart(file, size, name, contentType, expires)
	if err != nil {
		return nil, ErrMediaUploadFormat
	}
	raw, err := s.mediaFileRequest(ctx, a, http.MethodPost, "", data, mime, bodySize)
	if err != nil {
		return nil, err
	}
	var info OpenAIMediaFileInfo
	err = json.Unmarshal(raw, &info)
	if !upstreamFileID.MatchString(info.ID) {
		return nil, ErrMediaProvider
	}
	if err != nil || info.ExpiresAt <= time.Now().Unix() || info.Bytes != size || info.Purpose != "user_data" {
		s.discardOpenAIProviderMedia(ctx, a, info.ID)
		return nil, ErrMediaProvider
	}
	return &info, nil
}

func (s *OpenAIGatewayService) discardOpenAIProviderMedia(ctx context.Context, a *Account, id string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.mediaFileRequest(cleanup, a, http.MethodDelete, id, nil, "", 0); err != nil {
		slog.Error("media upload cleanup failed", "account_id", a.ID, "error", err)
	}
}

func (s *OpenAIGatewayService) DeleteOpenAIMedia(ctx context.Context, key *APIKey, id string) error {
	f, cache, err := s.lookupOpenAIMediaFile(ctx, key, id)
	if err != nil {
		return err
	}
	a, err := s.accountRepo.GetByID(ctx, f.AccountID)
	if err != nil {
		return ErrMediaProvider
	}
	if a == nil || !a.IsOpenAIApiKey() || mediaOrigin(a) != f.Origin {
		return ErrMediaOwnerConflict
	}
	if _, err = s.mediaFileRequest(ctx, a, http.MethodDelete, f.UpstreamID, nil, "", 0); err != nil {
		return err
	}
	if err = cache.DeleteMediaFile(ctx, id); err != nil {
		return ErrMediaStorage
	}
	return nil
}
