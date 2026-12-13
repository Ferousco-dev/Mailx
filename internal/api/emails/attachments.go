package emails

import (
	"encoding/base64"
	"fmt"
	"mime"
	"path"
	"strings"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/outbound"
)

const (
	MaxAttachments          = 10
	MaxTotalAttachmentBytes = 10 << 20 // 10 MiB decoded total
	maxAttachmentFilename   = 255
	maxContentIDLen         = 255
)

// AttachmentInput is one caller-uploaded attachment on POST /v1/emails or batch.
// Upload-only by design: URL fetching is intentionally unsupported (SSRF).
type AttachmentInput struct {
	Filename    string `json:"filename"`
	Content     string `json:"content"` // base64-encoded bytes
	ContentType string `json:"content_type,omitempty"`
	ContentID   string `json:"content_id,omitempty"` // when set, sent inline inside multipart/related
}

// EmailAttachment is the metadata returned for an attachment on GET /v1/emails/{id}
// (omitted once message content is deleted after delivery).
type EmailAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int    `json:"size_bytes"`
	ContentID   string `json:"content_id,omitempty"`
}

// blockedAttachmentExtensions rejects executable and script file extensions
// that mail providers block and attackers abuse.
var blockedAttachmentExtensions = map[string]bool{
	".ade": true, ".adp": true, ".app": true, ".bat": true, ".chm": true,
	".cmd": true, ".com": true, ".cpl": true, ".dll": true, ".exe": true,
	".hta": true, ".inf": true, ".ins": true, ".isp": true, ".jar": true,
	".js": true, ".jse": true, ".lnk": true, ".mdb": true, ".mde": true,
	".msc": true, ".msi": true, ".msp": true, ".pif": true, ".ps1": true,
	".psm1": true, ".reg": true, ".scf": true, ".scr": true, ".sct": true,
	".sh": true, ".shb": true, ".sys": true, ".vb": true, ".vbe": true,
	".vbs": true, ".wsf": true, ".wsh": true,
}

func cleanAttachmentFilename(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("attachment filename is required")
	}
	if strings.ContainsAny(s, "\r\n\x00") {
		return "", fmt.Errorf("attachment filename contains invalid control characters")
	}
	// Strip any directory path prefix (both POSIX and Windows separators).
	s = strings.ReplaceAll(s, "\\", "/")
	s = path.Base(s)
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return "", fmt.Errorf("attachment filename is invalid")
	}
	if len(s) > maxAttachmentFilename {
		return "", fmt.Errorf("attachment filename must be at most %d characters", maxAttachmentFilename)
	}
	ext := strings.ToLower(path.Ext(s))
	if blockedAttachmentExtensions[ext] {
		return "", fmt.Errorf("attachment file type %s is not allowed", ext)
	}
	return s, nil
}

func decodeAndValidateAttachments(in []AttachmentInput) ([]outbound.Attachment, *httpx.APIError) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > MaxAttachments {
		return nil, httpx.NewError(httpx.ErrValidation, "too_many_attachments",
			fmt.Sprintf("at most %d attachments are allowed per email", MaxAttachments))
	}
	out := make([]outbound.Attachment, 0, len(in))
	totalBytes := 0
	for i, item := range in {
		name, err := cleanAttachmentFilename(item.Filename)
		if err != nil {
			return nil, httpx.NewError(httpx.ErrValidation, "invalid_attachment", fmt.Sprintf("attachment %d: %s", i, err.Error()))
		}
		cleanedB64 := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, strings.TrimSpace(item.Content))
		if cleanedB64 == "" {
			return nil, httpx.NewError(httpx.ErrValidation, "invalid_attachment", fmt.Sprintf("attachment %d: content is required", i))
		}
		// Reject obviously oversized base64 before allocating full decode buffer.
		if base64.StdEncoding.DecodedLen(len(cleanedB64)) > MaxTotalAttachmentBytes+4 {
			return nil, httpx.NewError(httpx.ErrValidation, "attachments_too_large",
				fmt.Sprintf("total attachment size must be at most %d bytes", MaxTotalAttachmentBytes))
		}
		decoded, err := base64.StdEncoding.DecodeString(cleanedB64)
		if err != nil {
			return nil, httpx.NewError(httpx.ErrValidation, "invalid_attachment", fmt.Sprintf("attachment %d: content must be valid base64", i))
		}
		totalBytes += len(decoded)
		if totalBytes > MaxTotalAttachmentBytes {
			return nil, httpx.NewError(httpx.ErrValidation, "attachments_too_large",
				fmt.Sprintf("total attachment size must be at most %d bytes", MaxTotalAttachmentBytes))
		}

		ct := strings.TrimSpace(item.ContentType)
		if ct != "" {
			if strings.ContainsAny(ct, "\r\n\x00") {
				return nil, httpx.NewError(httpx.ErrValidation, "invalid_attachment", fmt.Sprintf("attachment %d: invalid content_type", i))
			}
			mt, _, perr := mime.ParseMediaType(ct)
			if perr != nil || mt == "" {
				return nil, httpx.NewError(httpx.ErrValidation, "invalid_attachment", fmt.Sprintf("attachment %d: invalid content_type", i))
			}
			ct = mt
		} else {
			if guessed := mime.TypeByExtension(strings.ToLower(path.Ext(name))); guessed != "" {
				if mt, _, perr := mime.ParseMediaType(guessed); perr == nil && mt != "" {
					ct = mt
				}
			}
			if ct == "" {
				ct = "application/octet-stream"
			}
		}

		cid := strings.TrimSpace(item.ContentID)
		if cid != "" {
			cid = strings.Trim(cid, "<>")
			if cid == "" || len(cid) > maxContentIDLen || strings.ContainsAny(cid, " \t\r\n\x00<>") {
				return nil, httpx.NewError(httpx.ErrValidation, "invalid_attachment", fmt.Sprintf("attachment %d: invalid content_id", i))
			}
		}

		out = append(out, outbound.Attachment{
			Filename:    name,
			ContentType: ct,
			Content:     decoded,
			ContentID:   cid,
		})
	}
	return out, nil
}
