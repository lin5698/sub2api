package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const OpenAIMediaCapabilitiesKey = "openai_media_capabilities"
const AstraMediaModel = "gpt-6.3-astra"

const (
	openAIMediaModeField = "sub2api_media_mode"
	localAVMode          = "local_av"
	localSeekMode        = "local_seek"
)

// Media support belongs to the actual upstream model, not to a public alias or a whole group.
type OpenAIMediaCapabilities struct {
	Audio        bool `json:"audio"`
	AudioFile    bool `json:"audio_file"`
	ClientVideo  bool `json:"client_video"`
	HostedVideo  bool `json:"hosted_video"`
	HostedStream bool `json:"hosted_stream"`
	LocalAV      bool `json:"local_av"`
	LocalSeek    bool `json:"local_seek"`
}

func (a *Account) mediaOverride(model string) (map[string]any, bool) {
	entries, _ := a.Extra[OpenAIMediaCapabilitiesKey].(map[string]any)
	entry, ok := entries[model].(map[string]any)
	return entry, ok && a.IsOpenAIApiKey()
}

func (a *Account) OpenAIMediaCapabilities(model string) OpenAIMediaCapabilities {
	metadata, _ := a.GetUpstreamModelMetadata(model)
	return a.mediaWithModalities(model, metadata.InputModalities)
}

func (a *Account) mediaWithModalities(model string, modalities []string) OpenAIMediaCapabilities {
	if !a.IsOpenAI() || !a.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityResponses) || resolveUpstreamProtocol(a, APIProtocolResponses, model, nil) != APIProtocolResponses {
		return OpenAIMediaCapabilities{}
	}
	if entry, ok := a.mediaOverride(model); ok {
		stable := a.hasStableMediaProject()
		hosted := stable && entry["hosted_video"] == true
		audio := entry["audio"] == true
		return OpenAIMediaCapabilities{
			Audio: audio, AudioFile: stable && entry["audio_file"] == true,
			ClientVideo: entry["client_video"] == true, HostedVideo: hosted,
			HostedStream: hosted && entry["hosted_stream"] == true,
			// Check each combination before the catalogue merges accounts.
			LocalAV:   audio && entry[localAVMode] == true,
			LocalSeek: audio && entry[localSeekMode] == true,
		}
	}
	return OpenAIMediaCapabilities{Audio: accountCodexModelSupportsAudioInput(a, model, modalities)}
}

type openAIMediaKey struct{}
type openAIMediaRequirement struct {
	audio, audioFile, client, hosted, stream bool
	localMode                                string
	accountID                                int64
	origin                                   string
	handles                                  *strings.Replacer
	fileIDs                                  []string
	wsModel                                  func(*Account, string) string
}

func (m openAIMediaRequirement) required() bool {
	return m.audio || m.audioFile || m.client || m.hosted
}
func (m openAIMediaRequirement) accepts(account *Account, model string) bool {
	if m.accountID != 0 && (account.ID != m.accountID || (m.origin != "" && mediaOrigin(account) != m.origin)) {
		return false
	}
	c := account.OpenAIMediaCapabilities(model)
	if (m.localMode == localAVMode && !c.LocalAV) || (m.localMode == localSeekMode && !c.LocalSeek) {
		return false
	}
	return (!m.audio || c.Audio) && (!m.audioFile || c.AudioFile) && (!m.client || c.ClientVideo) && (!m.hosted || (c.HostedVideo && (!m.stream || c.HostedStream)))
}

func OpenAIMediaUnavailable(ctx context.Context) string {
	m, _ := ctx.Value(openAIMediaKey{}).(openAIMediaRequirement)
	switch {
	case m.localMode != "":
		return "No available account supports " + m.localMode + " with inline audio for this model"
	case m.hosted && m.stream:
		return "No available account supports streaming hosted video; use stream=false or select a compatible group"
	case m.hosted:
		return "No available account can read this uploaded video"
	case m.client:
		return "No available account supports client video_read; use a supported group or upload a video and use execution=server"
	case m.audioFile:
		return "No available account can read this audio file"
	case m.audio:
		return "No available account supports native audio input"
	default:
		return ""
	}
}

var ErrMediaFileNotFound = errors.New("media file is unavailable or expired")
var ErrMediaStorage = errors.New("media file storage unavailable")
var ErrMediaOwnerConflict = errors.New("media files and previous_response_id must belong to the same upstream account")

// The provider enforces duration and decoded audio limits across compressed files,
// earlier turns and reads. The gateway can validate the inline transport without decoding the codec.
func validateInlineMedia(url, kind string) error {
	prefix, data, ok := strings.Cut(url, ",")
	mime := "data:" + kind + "/"
	if len(url) > 50<<20 || !ok || !strings.HasPrefix(prefix, mime) || !strings.HasSuffix(prefix, ";base64") || len(prefix) <= len(mime)+len(";base64") {
		return fmt.Errorf("expected a base64 %s data URL up to 50 MiB", kind)
	}
	n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding, strings.NewReader(data)))
	if err != nil || n == 0 {
		return fmt.Errorf("expected non-empty base64 %s data", kind)
	}
	return nil
}

func parseOpenAILocalMediaMode(root gjson.Result) (string, error) {
	// Check every metadata object. A duplicate after an unmarked first object
	// would otherwise be invisible to Get but visible to a last-key-wins decoder.
	var metadata, mode gjson.Result
	root.ForEach(func(key, value gjson.Result) bool {
		if key.Str == "metadata" && value.IsObject() {
			metadata, mode = value, value.Get(openAIMediaModeField)
		}
		return !mode.Exists()
	})
	if !mode.Exists() {
		return "", nil
	}
	if hasDuplicateJSONObjectKeys(root) || hasDuplicateJSONObjectKeys(metadata) {
		return "", errors.New("ambiguous fields in local media request or metadata")
	}
	if mode.Str != localAVMode && mode.Str != localSeekMode {
		return "", errors.New("metadata.sub2api_media_mode must be local_av or local_seek")
	}
	if root.Get("store").Type != gjson.False || root.Get("previous_response_id").Exists() {
		return "", errors.New("local media requires store=false and no previous_response_id")
	}
	stream := root.Get("stream")
	if stream.Exists() && stream.Type != gjson.False && stream.Type != gjson.True {
		return "", errors.New("local media expects a boolean stream field")
	}
	if mode.Str == localSeekMode && stream.Type == gjson.True {
		return "", errors.New("local_seek requires stream=false")
	}
	return mode.Str, nil
}

// Parse only protocol positions. A user's text or a function schema mentioning video_read is not a media request.
type mediaReference struct{ path, id, kind string }

func parseOpenAIMedia(body []byte) (openAIMediaRequirement, []mediaReference, error) {
	var m openAIMediaRequirement
	var files []mediaReference
	checkMode := bytes.Contains(body, []byte(openAIMediaModeField)) || JSONMayEscapePlainASCII(body)
	if !checkMode && !bytes.Contains(body, []byte("input_audio")) && !bytes.Contains(body, []byte("video_")) && !bytes.Contains(body, []byte("input_video")) && !bytes.Contains(body, []byte("file_id")) {
		return m, nil, nil
	}
	root := gjson.ParseBytes(body)
	m.stream = root.Get("stream").Bool()
	var tool string
	var err error
	if checkMode {
		m.localMode, err = parseOpenAILocalMediaMode(root)
		if err != nil {
			return m, nil, err
		}
	}
	local := m.localMode != ""
	var hasImage, hasReader bool
	input, tools := root.Get("input"), root.Get("tools")
	if local && (!input.IsArray() || (tools.Exists() && !tools.IsArray())) {
		return m, nil, errors.New("local media expects an input array and an optional tools array")
	}
	tools.ForEach(func(_, t gjson.Result) bool {
		if local {
			if hasDuplicateJSONObjectKeys(t) {
				err = errors.New("ambiguous tool fields in local media request")
				return false
			}
			if t.Get("type").Str == "function" && t.Get("name").Str == "read_local_frames" {
				hasReader = true
			}
		}
		if t.Get("type").String() == "video_read" {
			mode := t.Get("execution").String()
			if (mode != "server" && mode != "client") || tool != "" {
				err = errors.New("declare one video_read tool with execution=client or server")
				return false
			}
			tool = mode
		}
		return true
	})
	if err != nil {
		return m, nil, err
	}
	input.ForEach(func(i, item gjson.Result) bool {
		if local && (item.Get("file_id").Exists() || hasDuplicateJSONObjectKeys(item)) {
			err = errors.New("local media does not allow uploaded files or duplicate input fields")
			return false
		}
		itemType := item.Get("type").String()
		switch itemType {
		case "video_read_call", "video_metadata_call", "video_read_call_output", "video_metadata_call_output":
			fid := item.Get("file_id")
			execution := item.Get("execution").String()
			// A replayed server tool call can identify the upload by file_id alone.
			if execution == "" && fid.Exists() {
				execution = "server"
			}
			switch execution {
			case "server":
				m.hosted = true
				if fid.Exists() {
					files = append(files, mediaReference{fmt.Sprintf("input.%d.file_id", i.Int()), fid.String(), "video"})
				}
			case "", "client":
				if fid.Exists() {
					err = errors.New("client video calls cannot reference uploaded files")
					return false
				}
				m.client = true
			default:
				err = errors.New("video tool execution must be client or server")
				return false
			}
			if audio := item.Get("output.audio.audio_url"); audio.Exists() {
				err = validateInlineMedia(audio.String(), "audio")
				return err == nil
			}
		}
		// Tool results carry the same audio parts as messages, but under
		// output. Resolve their file handles before the client tools are lowered.
		field := "content"
		if itemType == "function_call_output" || itemType == "custom_tool_call_output" {
			field = "output"
		}
		content := item.Get(field)
		if !content.IsArray() {
			return true
		}
		content.ForEach(func(j, p gjson.Result) bool {
			fileID := p.Get("file_id")
			partType := p.Get("type").String()
			if field == "output" && !local && partType != "input_audio" {
				return true
			}
			if local {
				if fileID.Exists() || hasDuplicateJSONObjectKeys(p) {
					err = errors.New("local media does not allow uploaded files or duplicate content fields")
					return false
				}
				if partType == "input_image" {
					hasImage = true
					err = validateInlineMedia(p.Get("image_url").Str, "image")
					return err == nil
				}
			}
			fid := fileID.String()
			kind := ""
			switch partType {
			case "input_video":
				err = errors.New("use input_video_reference and a matching video_read tool, not input_video")
			case "input_audio":
				if fileID.Exists() {
					if fid == "" || p.Get("audio_url").Exists() {
						err = errors.New("input_audio must use only one of file_id and audio_url")
						return false
					}
					m.audioFile = true
					kind = "audio"
				} else {
					m.audio = true
					err = validateInlineMedia(p.Get("audio_url").String(), "audio")
				}
			case "input_video_reference":
				ref := p.Get("execution").String()
				if ref != tool || tool == "" {
					err = errors.New("input_video_reference and video_read require matching execution modes")
					return false
				}
				if ref == "client" {
					if fileID.Exists() || strings.TrimSpace(p.Get("video_id").String()) == "" {
						err = errors.New("client video requires a local video_id only")
					}
				} else {
					if fid == "" || p.Get("video_id").Exists() {
						err = errors.New("server video requires an uploaded file_id only")
					}
					kind = "video"
				}
			default:
				if strings.HasPrefix(fid, mediaFilePrefix) {
					err = errors.New("use uploaded media with input_audio or input_video_reference")
				}
			}
			if kind != "" {
				files = append(files, mediaReference{fmt.Sprintf("input.%d.%s.%d.file_id", i.Int(), field, j.Int()), fid, kind})
			}
			return err == nil
		})
		return err == nil
	})
	if err != nil {
		return m, nil, err
	}
	m.client = m.client || tool == "client"
	m.hosted = m.hosted || tool == "server"
	if local && (!m.audio || m.client || m.hosted) {
		return m, nil, errors.New("local media requires inline input_audio and cannot use native video")
	}
	if m.localMode == localAVMode && !hasImage {
		return m, nil, errors.New("local_av requires an inline input_image")
	}
	if m.localMode == localSeekMode && !hasReader {
		return m, nil, errors.New("local_seek requires the read_local_frames function tool")
	}
	if m.client && m.hosted {
		return m, nil, errors.New("cannot mix client and server video execution")
	}
	return m, files, nil
}

// File-backed continuations use a separate owner record. The ordinary HTTP
// owner allows other keys of the same user, which cannot own the upload.
type openAIMediaHistoryKey struct{}

type OpenAIMediaResponseFiles struct {
	UserID, KeyID int64
	FileIDs       []string
}

func mediaResponseKey(groupID int64, responseID string) string {
	return openAIHTTPResponseOwnerCacheKey(fmt.Sprintf("openai:media:response:%d:", groupID), strings.TrimSpace(responseID))
}

func (s *OpenAIGatewayService) mediaResponse(ctx context.Context, groupID int64, responseID string) (*OpenAIMediaResponseFiles, error) {
	cache, ok := s.cache.(OpenAIMediaFileCache)
	if !ok {
		return nil, nil
	}
	return cache.LoadMediaResponseFiles(ctx, mediaResponseKey(groupID, responseID))
}

func (s *OpenAIGatewayService) AuthorizeOpenAIHTTPContinuation(ctx context.Context, groupID int64, responseID string, userID, keyID int64) (context.Context, bool, error) {
	// Keep the existing in-process owner lookup on the ordinary text path.
	owned, ownerErr := s.ValidateOpenAIHTTPResponseOwner(ctx, groupID, responseID, userID, keyID)
	if owned {
		return ctx, true, nil
	}
	files, err := s.mediaResponse(ctx, groupID, responseID)
	if err != nil {
		return ctx, false, err
	}
	if files == nil {
		return ctx, false, ownerErr
	}
	if files.UserID != userID || files.KeyID != keyID {
		return ctx, false, nil
	}
	return context.WithValue(ctx, openAIMediaHistoryKey{}, files.FileIDs), true, nil
}

// PrepareOpenAIMedia resolves local handles before scheduling. A file can never be retried on a different project.
func (s *OpenAIGatewayService) PrepareOpenAIMedia(ctx context.Context, key *APIKey, body []byte, previous string) (context.Context, []byte, bool, error) {
	m, refs, err := parseOpenAIMedia(body)
	inherited, _ := ctx.Value(openAIMediaHistoryKey{}).([]string)
	if err != nil || !m.required() && len(inherited) == 0 {
		return ctx, body, false, err
	}
	if m.localMode != "" {
		if previous != "" || len(inherited) != 0 {
			return ctx, nil, false, errors.New("local media cannot continue a stored response")
		}
		body, err = sjson.DeleteBytes(body, "metadata."+openAIMediaModeField)
		if err != nil {
			return ctx, nil, false, err
		}
	}
	if previous != "" {
		m.accountID, err = s.getOpenAIWSStateStore().GetResponseAccount(ctx, derefGroupID(key.GroupID), previous)
		if err != nil {
			return ctx, nil, false, ErrMediaStorage
		}
		if m.accountID == 0 {
			return ctx, nil, false, ErrMediaOwnerConflict
		}
	}
	// Reopen every inherited handle on each turn. The owner record can outlive
	// the provider TTL, and deletion must also take effect on stored responses.
	if len(inherited) != 0 {
		m.stream = gjson.GetBytes(body, "stream").Bool()
		for _, id := range inherited {
			refs = append(refs, mediaReference{id: id})
		}
	}
	var handles []string
	files := make(map[string]*OpenAIMediaFile, len(refs))
	for _, ref := range refs {
		file, seen := files[ref.id]
		if !seen {
			file, err = s.OpenAIMediaFile(ctx, key, ref.id)
			if err != nil {
				return ctx, nil, false, err
			}
			if m.accountID != 0 && (m.accountID != file.AccountID || m.origin != "" && m.origin != file.Origin) {
				return ctx, nil, false, ErrMediaOwnerConflict
			}
			m.accountID, m.origin = file.AccountID, file.Origin
			m.fileIDs = append(m.fileIDs, ref.id)
			handles = append(handles, file.UpstreamID, ref.id)
			files[ref.id] = file
		}
		if ref.path == "" {
			m.hosted = m.hosted || file.Kind == "video"
			m.audioFile = m.audioFile || file.Kind == "audio"
			continue
		}
		if file.Kind != ref.kind {
			return ctx, nil, false, errors.New("the uploaded file does not match the requested media type")
		}
		body, err = sjson.SetBytes(body, ref.path, file.UpstreamID)
		if err != nil {
			return ctx, nil, false, err
		}
	}
	if m.client && m.hosted {
		return ctx, nil, false, errors.New("cannot mix client and server video execution")
	}
	if len(handles) > 0 {
		m.handles = strings.NewReplacer(handles...)
	}
	return context.WithValue(ctx, openAIMediaKey{}, m), body, true, nil
}

// A provider may echo file handles in tool results and errors. Restore them at
// the wire boundary, before forwarding an HTTP response or a complete SSE line.
func restoreOpenAIMediaHandles[T ~string | ~[]byte](ctx context.Context, payload T) T {
	m, ok := ctx.Value(openAIMediaKey{}).(openAIMediaRequirement)
	if !ok || m.handles == nil {
		return payload
	}
	return T(m.handles.Replace(string(payload)))
}
