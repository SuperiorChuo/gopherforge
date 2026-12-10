package system

import (
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	service "github.com/go-admin-kit/services/file/internal/service/system"
	"github.com/go-admin-kit/services/shared/pkg/authz"
	"github.com/go-admin-kit/services/shared/pkg/response"
)

// PresignUpload issues a time-bounded S3/MinIO direct PUT URL and signed
// upload token, or returns {supported:false, mode:"local"} on local storage.
func (a *FileAPI) PresignUpload(c *gin.Context) {
	var req service.PresignUploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "file_name and file_size are required")
		return
	}
	if req.FileSize <= 0 {
		response.BadRequest(c, "file_size must be positive")
		return
	}

	result, err := a.fileService.PresignUploadContext(c.Request.Context(), req, currentUserID(c))
	if err != nil {
		writeSystemFileServiceError(c, "failed to create presigned upload URL", err)
		return
	}
	response.Success(c, result)
}

// ConfirmPresignUpload verifies an object uploaded directly to object storage
// and registers its metadata record in the database.
func (a *FileAPI) ConfirmPresignUpload(c *gin.Context) {
	var req service.PresignConfirmRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "upload_token is required")
		return
	}

	record, err := a.fileService.ConfirmPresignUploadContext(c.Request.Context(), req, currentUserID(c))
	if err != nil {
		writeSystemFileServiceError(c, "failed to confirm presigned upload", err)
		return
	}
	signFileURLs(record)
	response.SuccessWithMessage(c, "file uploaded successfully", record)
}

// PresignDownload issues a temporary direct download URL for S3/MinIO objects,
// or returns a proxy fallback URL for files stored on local disk.
func (a *FileAPI) PresignDownload(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 32)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid file id")
		return
	}

	var expiry time.Duration
	if raw := c.Query("expires_seconds"); raw != "" {
		secs, parseErr := strconv.Atoi(raw)
		if parseErr != nil || secs <= 0 {
			response.BadRequest(c, "expires_seconds must be a positive integer")
			return
		}
		expiry = time.Duration(secs) * time.Second
	}

	dataScope, err := authz.ResolveUserDataScopeFromContext(c)
	if err != nil {
		internalServerError(c, "failed to resolve file data scope", err)
		return
	}

	file, err := a.fileService.GetFileByIDInScopeContext(c.Request.Context(), uint(id), dataScope)
	if err != nil {
		writeSystemFileServiceError(c, "failed to get file for presigned download", err)
		return
	}

	result, err := a.fileService.PresignDownloadContext(c.Request.Context(), file, expiry)
	if err != nil {
		writeSystemFileServiceError(c, "failed to create presigned download URL", err)
		return
	}
	response.Success(c, result)
}
