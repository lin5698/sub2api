package handler

import (
	"errors"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func (h *OpenAIGatewayHandler) mediaError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrMediaFileNotFound):
		h.errorResponse(c, 404, "file_not_found", err.Error())
	case errors.Is(err, service.ErrMediaProvider):
		h.errorResponse(c, 502, "upstream_error", err.Error())
	case errors.Is(err, service.ErrMediaStorage), errors.Is(err, service.ErrMediaNoAccount):
		h.errorResponse(c, 503, "media_unavailable", err.Error())
	default:
		h.errorResponse(c, 400, "invalid_request_error", err.Error())
	}
}

func (h *OpenAIGatewayHandler) GetMediaFile(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, 401, "authentication_error", "Invalid API key")
		return
	}
	f, err := h.gatewayService.OpenAIMediaFile(c.Request.Context(), key, c.Param("file_id"))
	if err != nil {
		h.mediaError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, f.OpenAIMediaFileInfo)
}

func (h *OpenAIGatewayHandler) DeleteMediaFile(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, 401, "authentication_error", "Invalid API key")
		return
	}
	id := c.Param("file_id")
	if err := h.gatewayService.DeleteOpenAIMedia(c.Request.Context(), key, id); err != nil {
		h.mediaError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "object": "file", "deleted": true})
}

func parseMediaUpload(form *multipart.Form) (*multipart.FileHeader, string, int64, error) {
	if len(form.File) != 1 || len(form.File["file"]) != 1 || len(form.Value["purpose"]) != 1 || form.Value["purpose"][0] != "user_data" {
		return nil, "", 0, service.ErrMediaUploadFormat
	}
	f := form.File["file"][0]
	if f.Size <= 0 || strings.ContainsAny(f.Filename, "\r\n") {
		return nil, "", 0, service.ErrMediaUploadFormat
	}
	var expires int64
	if len(form.Value) != 1 {
		if len(form.Value) != 3 || len(form.Value["expires_after[anchor]"]) != 1 || form.Value["expires_after[anchor]"][0] != "created_at" || len(form.Value["expires_after[seconds]"]) != 1 {
			return nil, "", 0, service.ErrMediaUploadFormat
		}
		ttl, err := strconv.ParseInt(form.Value["expires_after[seconds]"][0], 10, 64)
		if err != nil || ttl < 3600 || ttl > 2592000 {
			return nil, "", 0, errors.New("expires_after[seconds] must be between 3600 and 2592000")
		}
		expires = ttl
	}
	mime := map[string]string{".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".wav": "audio/wav", ".mp3": "audio/mpeg", ".flac": "audio/flac", ".m4a": "audio/mp4", ".ogg": "audio/ogg"}[strings.ToLower(filepath.Ext(f.Filename))]
	if mime == "" {
		return nil, "", 0, service.ErrMediaUploadFormat
	}
	return f, mime, expires, nil
}

func (h *OpenAIGatewayHandler) UploadMediaFile(c *gin.Context) {
	key, ok := middleware.GetAPIKeyFromContext(c)
	if !ok {
		h.errorResponse(c, 401, "authentication_error", "Invalid API key")
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		h.errorResponse(c, 401, "authentication_error", "Missing user")
		return
	}
	log := requestLogger(c, "openai.files.upload")
	ctx := c.Request.Context()
	subscription, _ := middleware.GetSubscriptionFromContext(c)
	if err := h.billingCacheService.CheckBillingEligibility(ctx, key.User, key, key.Group, subscription, service.QuotaPlatform(ctx, key)); err != nil {
		status, code, msg, _ := billingErrorDetails(err)
		h.errorResponse(c, status, code, msg)
		return
	}
	started := false
	release, ok := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &started, log)
	if !ok {
		return
	}
	defer release()
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, service.MaxOpenAIMediaUpload+(1<<20))
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) || errors.Is(err, multipart.ErrMessageTooLarge) {
			h.errorResponse(c, 413, "file_too_large", "Upload exceeds the request size limit")
			return
		}
		h.mediaError(c, service.ErrMediaUploadFormat)
		return
	}
	form := c.Request.MultipartForm
	defer func() {
		if err := form.RemoveAll(); err != nil {
			log.Warn("openai.media_upload_cleanup_failed", zap.Error(err))
		}
	}()
	// The optional public model selects the same route as the follow-up Responses request.
	// Standard Files requests omit it. Never send this local field to the provider.
	model := service.AstraMediaModel
	if values, ok := form.Value["model"]; ok {
		if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			h.mediaError(c, errors.New("expected one non-empty model"))
			return
		}
		model = strings.TrimSpace(values[0])
		delete(form.Value, "model")
	}
	f, mime, expires, err := parseMediaUpload(form)
	if err != nil {
		h.mediaError(c, err)
		return
	}
	if f.Size > service.MaxOpenAIMediaUpload {
		h.errorResponse(c, 413, "file_too_large", "File exceeds 100 MiB")
		return
	}
	kind, _, _ := strings.Cut(mime, "/")
	sel, err := h.gatewayService.SelectOpenAIMediaUpload(ctx, key, kind, model)
	if err != nil {
		if errors.Is(err, service.ErrMediaNoAccount) {
			h.mediaError(c, err)
			return
		}
		status, code, msg, _ := billingErrorDetails(err)
		h.errorResponse(c, status, code, msg)
		return
	}
	releaseAccount, result := h.acquireResponsesAccountSlot(c, key.GroupID, "", sel, false, &started, log)
	if result != openAISlotAcquireOK {
		if result == openAISlotAcquireProfitVetoed {
			h.mediaError(c, service.ErrMediaNoAccount)
		}
		return
	}
	defer releaseAccount()
	info, err := h.gatewayService.UploadOpenAIMedia(ctx, key, sel.Account, f, kind, mime, expires)
	if err != nil {
		h.mediaError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, info)
}
