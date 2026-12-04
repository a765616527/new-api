package gemini

import (
	"bytes"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// Some Gemini relays store generated images in object storage and answer with
// a fileData part (an http(s) URL, often next to a text part repeating the
// link) instead of the inlineData Google's own API returns. Clients written
// against the official API read only inlineData and see no image, so replies
// are rewritten into the official shape before they reach the client.

// geminiFileImage is one downloaded fileData image.
type geminiFileImage struct {
	MimeType string
	Data     string // base64
}

// inlineGeminiFileImages downloads every http(s) image fileData part of a
// generateContent reply and replaces it with inlineData, dropping text parts
// that only repeat such a link. It returns the body unchanged when there is
// nothing to rewrite. A failed download leaves that part as it is.
func inlineGeminiFileImages(c *gin.Context, body []byte) []byte {
	if !bytes.Contains(body, []byte("fileData")) && !bytes.Contains(body, []byte("file_data")) {
		return body
	}
	var reply map[string]any
	if err := common.Unmarshal(body, &reply); err != nil {
		return body
	}
	if !rewriteGeminiFileImages(c, reply, nil) {
		return body
	}
	out, err := common.Marshal(reply)
	if err != nil {
		return body
	}
	return out
}

// rewriteGeminiFileImages rewrites the reply in place and reports whether it
// changed. When urls is not nil, the original URL of each inlined image is
// appended to it in part order.
func rewriteGeminiFileImages(c *gin.Context, reply map[string]any, urls *[]string) bool {
	candidates, _ := reply["candidates"].([]any)
	changed := false
	for _, rawCandidate := range candidates {
		candidate, _ := rawCandidate.(map[string]any)
		content, _ := candidate["content"].(map[string]any)
		parts, _ := content["parts"].([]any)
		if len(parts) == 0 {
			continue
		}
		var links []string
		for i, rawPart := range parts {
			part, _ := rawPart.(map[string]any)
			uri, mime, key := geminiPartFileImage(part)
			if uri == "" {
				continue
			}
			image, err := downloadGeminiFileImage(c, uri, mime)
			if err != nil {
				logger.LogWarn(c, common.LogText("gemini fileData image download failed, part kept as a link: %s", err.Error()))
				continue
			}
			inline := make(map[string]any, len(part))
			for k, v := range part {
				if k != key {
					inline[k] = v
				}
			}
			inline["inlineData"] = map[string]any{"mimeType": image.MimeType, "data": image.Data}
			parts[i] = inline
			links = append(links, uri)
			if urls != nil {
				*urls = append(*urls, uri)
			}
			changed = true
		}
		if len(links) == 0 {
			continue
		}
		kept := parts[:0]
		for _, rawPart := range parts {
			part, _ := rawPart.(map[string]any)
			if text, ok := part["text"].(string); ok && len(part) == 1 && textOnlyRepeatsLinks(text, links) {
				continue
			}
			kept = append(kept, rawPart)
		}
		content["parts"] = kept
	}
	return changed
}

// geminiPartFileImage returns the URL, MIME type and member name of a fileData
// part that points at an http(s) image, or an empty URL.
func geminiPartFileImage(part map[string]any) (uri, mime, key string) {
	for _, name := range []string{"fileData", "file_data"} {
		file, ok := part[name].(map[string]any)
		if !ok {
			continue
		}
		uri = firstString(file, "fileUri", "file_uri")
		mime = strings.ToLower(firstString(file, "mimeType", "mime_type"))
		lower := strings.ToLower(uri)
		if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
			return "", "", ""
		}
		if mime != "" && !strings.HasPrefix(mime, "image/") {
			return "", "", ""
		}
		return uri, mime, name
	}
	return "", "", ""
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// textOnlyRepeatsLinks reports whether a text part says nothing but the
// links, bare or as markdown images / links.
func textOnlyRepeatsLinks(text string, links []string) bool {
	found := false
	for _, link := range links {
		if strings.Contains(text, link) {
			found = true
			text = strings.ReplaceAll(text, link, "")
		}
	}
	if !found {
		return false
	}
	rest := strings.Map(func(r rune) rune {
		switch r {
		case '!', '[', ']', '(', ')', '<', '>', ' ', '\n', '\r', '\t':
			return -1
		}
		return r
	}, text)
	rest = strings.ToLower(rest)
	for _, word := range []string{"image", "图片"} {
		rest = strings.ReplaceAll(rest, word, "")
	}
	return rest == ""
}

func downloadGeminiFileImage(c *gin.Context, uri, mime string) (*geminiFileImage, error) {
	cached, err := service.LoadFileSource(c, types.NewURLFileSource(uri), "gemini_file_image")
	if err != nil {
		return nil, err
	}
	data, err := cached.GetBase64Data()
	if err != nil {
		return nil, err
	}
	if detected := strings.ToLower(cached.MimeType); strings.HasPrefix(detected, "image/") {
		mime = detected
	}
	if mime == "" {
		mime = "image/png"
	}
	return &geminiFileImage{MimeType: mime, Data: data}, nil
}
