package openai

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/MoeForge/moego/ojson"
	"github.com/gin-gonic/gin"
)

// Some OpenAI-compatible image relays store the picture in object storage and
// answer with data[].url (often next to an empty b64_json) even when the
// client asked for Base64. gpt-image models on the official API answer only
// with b64_json, so clients written against it find no image. When the client
// expects Base64, each such image is downloaded and returned as b64_json.

// openaiImageWantsBase64 reports whether the client expects b64_json images:
// it asked for b64_json, or it named no response_format for a gpt-image model,
// whose official answer is always Base64. An explicit url request keeps URLs.
func openaiImageWantsBase64(c *gin.Context, info *relaycommon.RelayInfo) bool {
	format := ""
	if request, ok := info.Request.(*dto.ImageRequest); ok && request != nil {
		format = request.ResponseFormat
	}
	// Multipart image edits keep their fields in the parsed form.
	if format == "" && c.Request != nil && c.Request.MultipartForm != nil {
		if values := c.Request.MultipartForm.Value["response_format"]; len(values) > 0 {
			format = values[0]
		}
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "" {
		return format == "b64_json"
	}
	return strings.HasPrefix(strings.ToLower(info.OriginModelName), "gpt-image")
}

// inlineOpenAIImageURLs returns the response body with every image that came
// only as a url turned into b64_json, dropping the url as the official answer
// has none. http(s) URLs are downloaded under the fetch SSRF settings; data
// URLs are unwrapped. The body is returned unchanged when there is nothing to
// rewrite, and an image whose download fails keeps its url.
func inlineOpenAIImageURLs(c *gin.Context, body []byte) []byte {
	pending := false
	for _, image := range ojson.GetBytesNoCopy(body, "data").Array() {
		if openaiImageDataHasField(image, "url") && !openaiImageDataHasField(image, "b64_json") {
			pending = true
			break
		}
	}
	if !pending {
		return body
	}

	var reply map[string]any
	if err := common.Unmarshal(body, &reply); err != nil {
		return body
	}
	var images []any
	switch data := reply["data"].(type) {
	case []any:
		images = data
	case map[string]any:
		images = []any{data}
	}
	changed := false
	for _, entry := range images {
		image, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		link, _ := image["url"].(string)
		link = strings.TrimSpace(link)
		if existing, _ := image["b64_json"].(string); link == "" || existing != "" {
			continue
		}
		encoded, err := openaiImageURLBase64(c, link)
		if err != nil {
			logger.LogWarn(c, common.LogText("openai image url download failed, url kept: %s", common.MaskSensitiveInfo(err.Error(), common.UpstreamAddresses(c)...)))
			continue
		}
		image["b64_json"] = encoded
		delete(image, "url")
		changed = true
	}
	if !changed {
		return body
	}
	out, err := common.Marshal(reply)
	if err != nil {
		return body
	}
	return out
}

// openaiImageURLBase64 returns the Base64 data of the image a response url
// points at.
func openaiImageURLBase64(c *gin.Context, link string) (string, error) {
	lower := strings.ToLower(link)
	if strings.HasPrefix(lower, "data:") {
		header, data, found := strings.Cut(link, ",")
		if !found || !strings.HasPrefix(strings.ToLower(header), "data:image/") || !strings.HasSuffix(strings.ToLower(header), ";base64") || data == "" {
			return "", fmt.Errorf("unsupported data url")
		}
		return data, nil
	}
	if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
		return "", fmt.Errorf("unsupported url scheme")
	}
	cached, err := service.LoadFileSource(c, types.NewURLFileSource(link), "openai_image_url")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(strings.ToLower(cached.MimeType), "image/") {
		return "", fmt.Errorf("downloaded content is %s, not an image", cached.MimeType)
	}
	return cached.GetBase64Data()
}
