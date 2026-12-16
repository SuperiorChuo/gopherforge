package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-kit/services/im/internal/authjwt"
	"github.com/go-admin-kit/services/im/internal/storage"
	"github.com/google/uuid"
)

// 附件上传（M2.1 → M5 存储）：访客与坐席共用同一
// 端点；对象写入 Server.Storage（栈中为 MinIO，开发环境为本地磁盘），
// key 形如 "<yyyymm>/<uuid><ext>"，并经如下路径回放：
// /im/uploads/<key>.
//
// 访问模型：能力 URL。key 内嵌来自 google/uuid 的 v4 UUID，
// 其熵取自 crypto/rand（122 位，不可枚举），因此
// 持有 URL 即视为持有凭据。带过期时间的签名 URL 会破坏
// 消息历史：客户端在发送时会把 URL 持久化进消息内容 JSON，
// 历史消息按原样重放，因此任何内嵌的过期时间都会失效。
// 响应被标记为 Cache-Control: private，以免共享缓存
// 把一个访客的附件提供给另一个访客。

const (
	attachmentMaxBytes = 10 << 20 // 10 MB
)

// imageExts 中的扩展名在客户端内联渲染；fileExts 中的其余扩展名渲染为
// 下载链接。两个集合之外的扩展名一律拒绝。
var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
}

var fileExts = map[string]bool{
	".pdf": true, ".txt": true, ".zip": true, ".doc": true, ".docx": true,
	".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true, ".csv": true,
	".mp4": true, ".mp3": true,
}

// UploadAttachment 处理 POST /api/v1/im/attachments（multipart "file"）。
// 认证：访客 token 或坐席 token，解析顺序与 SendMessage 相同。
func (s *Server) UploadAttachment(c *gin.Context) {
	senderOK := false
	if tok := bearer(c); tok != "" {
		if _, err := authjwt.ParseGuest(s.Secret, tok); err == nil {
			senderOK = true
		}
	}
	if !senderOK {
		if _, ok := s.requireAgent(c); !ok {
			return
		}
	}

	fh, err := c.FormFile("file")
	if err != nil {
		Fail(c, http.StatusBadRequest, "missing file field")
		return
	}
	if fh.Size <= 0 || fh.Size > attachmentMaxBytes {
		Fail(c, http.StatusBadRequest, fmt.Sprintf("file size must be 1B-%dMB", attachmentMaxBytes>>20))
		return
	}

	ext := strings.ToLower(filepath.Ext(fh.Filename))
	msgType := ""
	switch {
	case imageExts[ext]:
		msgType = "image"
	case fileExts[ext]:
		msgType = "file"
	default:
		Fail(c, http.StatusBadRequest, "unsupported file type: "+ext)
		return
	}

	key := time.Now().Format("200601") + "/" + uuid.NewString() + ext
	src, err := fh.Open()
	if err != nil {
		Fail(c, http.StatusBadRequest, "unreadable file")
		return
	}
	defer src.Close()

	// 绝不信任客户端 multipart Content-Type；基于前 512 字节魔数嗅探 + 白名单扩展名
	// 服务端决定 MIME，并拦截 HTML/SVG/XML/JS 活跃内容与伪装图片。
	var sniffBuf [512]byte
	n, readErr := io.ReadFull(src, sniffBuf[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		Fail(c, http.StatusBadRequest, "unreadable file")
		return
	}
	head := sniffBuf[:n]
	serverMIME := storage.SafeContentType(key)
	if err := validateSniffedAttachment(ext, serverMIME, head); err != nil {
		Fail(c, http.StatusBadRequest, err.Error())
		return
	}

	body := io.MultiReader(bytes.NewReader(head), src)
	if err := s.Storage.Save(c.Request.Context(), key, body, fh.Size, serverMIME); err != nil {
		Fail(c, http.StatusInternalServerError, "storage unavailable")
		return
	}

	OK(c, gin.H{
		"url":      "/im/uploads/" + key,
		"name":     fh.Filename,
		"size":     fh.Size,
		"mime":     serverMIME,
		"msg_type": msgType,
	})
}

func validateSniffedAttachment(ext, expectedMIME string, head []byte) error {
	detected := http.DetectContentType(head)
	if storage.IsUnsafeContentType(detected) || looksLikeActiveMarkup(head) {
		return errors.New("unsupported or unsafe file content")
	}
	if imageExts[ext] {
		detectedBase := baseMediaType(detected)
		expectedBase := baseMediaType(expectedMIME)
		if detectedBase != expectedBase {
			return errors.New("image content does not match file extension")
		}
	}
	return nil
}

func looksLikeActiveMarkup(head []byte) bool {
	trimmed := bytes.TrimPrefix(head, []byte{0xEF, 0xBB, 0xBF})
	trimmed = bytes.TrimSpace(trimmed)
	lower := strings.ToLower(string(trimmed))
	return strings.HasPrefix(lower, "<svg") ||
		strings.HasPrefix(lower, "<!doctype html") ||
		strings.HasPrefix(lower, "<html") ||
		strings.HasPrefix(lower, "<script")
}

func baseMediaType(raw string) string {
	mt, _, err := mime.ParseMediaType(raw)
	if err != nil {
		mt = strings.Split(raw, ";")[0]
	}
	return strings.ToLower(strings.TrimSpace(mt))
}

var safeInlineMediaTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
	"audio/mpeg": true,
	"video/mp4":  true,
}

// ServeAttachment 处理 GET /im/uploads/*key：先从 Storage 流式读取，
// 失败时回退到遗留本地目录（im_uploads 卷上 MinIO 之前的文件）。
// 随机 UUID key 即访问能力（参见包注释），因此响应
// 必须避开共享缓存。
func (s *Server) ServeAttachment(c *gin.Context) {
	key, err := storage.CleanKey(c.Param("key"))
	if err != nil {
		Fail(c, http.StatusBadRequest, "bad path")
		return
	}
	safeContentType := storage.SafeContentType(key)
	body, size, _, err := s.Storage.Open(c.Request.Context(), key)
	if err != nil && s.UploadDir != "" && s.Storage.Type() != "local" {
		// 遗留回退：对象存储启用前上传的文件（复用同一安全响应头与白名单 MIME）
		p := filepath.Join(s.UploadDir, filepath.FromSlash(key))
		if info, statErr := os.Stat(p); statErr == nil && !info.IsDir() {
			if f, openErr := os.Open(p); openErr == nil {
				defer f.Close()
				setAttachmentHeaders(c, key, safeContentType)
				c.DataFromReader(http.StatusOK, info.Size(), safeContentType, f, nil)
				return
			}
		}
	}
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			Fail(c, http.StatusNotFound, "not found")
			return
		}
		Fail(c, http.StatusInternalServerError, "storage unavailable")
		return
	}
	defer body.Close()
	setAttachmentHeaders(c, key, safeContentType)
	c.DataFromReader(http.StatusOK, size, safeContentType, body, nil)
}

// setAttachmentHeaders 将附件响应标记为共享代理不可缓存（URL 本身就是凭据），
// 强制 nosniff + sandbox CSP，并仅对白名单光栅图片/音视频放行 inline，其余一律 attachment。
func setAttachmentHeaders(c *gin.Context, key, contentType string) {
	c.Header("Cache-Control", "private, max-age=31536000, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")

	filename := strings.NewReplacer("\r", "_", "\n", "_").Replace(filepath.Base(key))
	if filename == "" || filename == "." || filename == "/" {
		filename = "attachment"
	}
	disposition := "attachment"
	if safeInlineMediaTypes[baseMediaType(contentType)] {
		disposition = "inline"
	}
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filename}))
}
