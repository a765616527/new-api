package gemini

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// OpenAI image generation (/v1/images/generations) and image edits
// (/v1/images/edits) on Gemini image models ("Nano Banana"), which Google
// serves only through generateContent. Each image is one generateContent
// call: n > 1 sends the same request n times concurrently. Reference images
// (multipart files on edits, image / images in JSON) become inline parts.

const (
	geminiImageMaxN         = 4
	geminiImageMaxRefs      = 14
	geminiImageStateKey     = "gemini_image_state"
	geminiImageResponseKind = "gemini_image_multi"
)

var geminiImageAspectRatios = []string{"1:1", "2:3", "3:2", "3:4", "4:3", "4:5", "5:4", "9:16", "16:9", "21:9"}

// Nano Banana 3 draws four more shapes; earlier models reject them.
var nanoBanana3AspectRatios = append(append([]string{}, geminiImageAspectRatios...), "1:4", "4:1", "1:8", "8:1")

// isNanoBanana3 reports Nano Banana 3 (gemini-nano-banana-3 and its aliases),
// the first Gemini image model with a transparent background and a choice
// of output format.
func isNanoBanana3(model string) bool {
	return strings.Contains(strings.ToLower(model), "nano-banana-3")
}

func aspectRatiosFor(nb3 bool) []string {
	if nb3 {
		return nanoBanana3AspectRatios
	}
	return geminiImageAspectRatios
}

// geminiImageState is what the request side tells the response side.
type geminiImageState struct {
	N              int
	ResponseFormat string
}

// isGeminiImageModel reports a Gemini image model (not Imagen).
func isGeminiImageModel(model string) bool {
	m := strings.ToLower(model)
	if strings.HasPrefix(m, "imagen") {
		return false
	}
	return strings.Contains(m, "-image") || strings.Contains(m, "nano-banana")
}

func isGeminiImageRelay(info *relaycommon.RelayInfo) bool {
	return (info.RelayMode == constant.RelayModeImagesGenerations || info.RelayMode == constant.RelayModeImagesEdits) &&
		isGeminiImageModel(info.UpstreamModelName)
}

func badImageRequest(err error) error {
	return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

func (a *Adaptor) convertGeminiImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	prompt := strings.TrimSpace(request.Prompt)
	if prompt == "" {
		return nil, badImageRequest(errors.New("prompt is required"))
	}
	n := 1
	if request.N != nil && *request.N > 0 {
		n = int(*request.N)
	}
	if n > geminiImageMaxN {
		return nil, badImageRequest(fmt.Errorf("n must be between 1 and %d for Gemini image models", geminiImageMaxN))
	}

	responseFormat := strings.ToLower(strings.TrimSpace(request.ResponseFormat))
	var refs []map[string]any
	if form := c.Request.MultipartForm; form != nil {
		if responseFormat == "" {
			responseFormat = strings.ToLower(strings.TrimSpace(firstFormValue(form, "response_format")))
		}
		parts, err := multipartImageParts(form)
		if err != nil {
			return nil, badImageRequest(err)
		}
		refs = append(refs, parts...)
	}
	for _, raw := range [][]byte{request.Image, request.Images} {
		parts, err := jsonImageParts(c, raw)
		if err != nil {
			return nil, badImageRequest(err)
		}
		refs = append(refs, parts...)
	}
	if len(refs) > geminiImageMaxRefs {
		return nil, badImageRequest(fmt.Errorf("at most %d reference images are supported", geminiImageMaxRefs))
	}

	nb3 := isNanoBanana3(info.UpstreamModelName)
	ratios := aspectRatiosFor(nb3)
	aspectRatio, imageSize, err := geminiImageShape(request.Size, request.Quality, info.OriginModelName, ratios)
	if err != nil {
		return nil, badImageRequest(err)
	}
	// Clients written for other gateways name the output size and shape in
	// their own members: image_size / resolution ("2K") and aspect_ratio.
	hints := imageRequestHints(c, request)
	if v := strings.ToUpper(firstNonEmpty(hints["image_size"], hints["imageSize"], hints["resolution"])); v == "1K" || v == "2K" || v == "4K" {
		imageSize = v
	}
	if v := firstNonEmpty(hints["aspect_ratio"], hints["aspectRatio"]); v != "" {
		if a, b, ok := parseAspectRatio(v); ok {
			aspectRatio = nearestAspectRatio(float64(a)/float64(b), ratios)
		}
	}
	imageConfig := map[string]any{}
	if aspectRatio != "" {
		imageConfig["aspectRatio"] = aspectRatio
	}
	if imageSize != "" {
		imageConfig["imageSize"] = imageSize
	}
	if nb3 {
		applyNanoBanana3Output(imageConfig, imageRequestString(c, request.Background, "background"),
			imageRequestString(c, request.OutputFormat, "output_format"))
	}
	generationConfig := map[string]any{"responseModalities": []string{"IMAGE"}}
	if len(imageConfig) > 0 {
		generationConfig["imageConfig"] = imageConfig
	}

	parts := make([]any, 0, len(refs)+1)
	for _, ref := range refs {
		parts = append(parts, ref)
	}
	parts = append(parts, map[string]any{"text": prompt})

	c.Set(geminiImageStateKey, &geminiImageState{N: n, ResponseFormat: responseFormat})
	return map[string]any{
		"contents":         []any{map[string]any{"role": "user", "parts": parts}},
		"generationConfig": generationConfig,
	}, nil
}

var imageHintKeys = []string{"image_size", "imageSize", "resolution", "aspect_ratio", "aspectRatio"}

// imageRequestHints reads the non-OpenAI size members from the JSON body's
// extra fields or the multipart form.
func imageRequestHints(c *gin.Context, request dto.ImageRequest) map[string]string {
	hints := map[string]string{}
	for _, key := range imageHintKeys {
		if raw, ok := request.Extra[key]; ok {
			var v any
			if common.Unmarshal(raw, &v) == nil {
				switch t := v.(type) {
				case string:
					hints[key] = strings.TrimSpace(t)
				case float64:
					hints[key] = strconv.FormatFloat(t, 'f', -1, 64)
				}
			}
		}
		if form := c.Request.MultipartForm; form != nil && hints[key] == "" {
			hints[key] = strings.TrimSpace(firstFormValue(form, key))
		}
	}
	return hints
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstFormValue(form *multipart.Form, key string) string {
	if values := form.Value[key]; len(values) > 0 {
		return values[0]
	}
	return ""
}

// multipartImageParts reads the image files of an edit request: image,
// image[], image[0]… (the mask is ignored: Gemini edits from the prompt).
func multipartImageParts(form *multipart.Form) ([]map[string]any, error) {
	var parts []map[string]any
	for _, key := range sortedImageFileKeys(form) {
		for _, header := range form.File[key] {
			file, err := header.Open()
			if err != nil {
				return nil, fmt.Errorf("read image %q: %w", header.Filename, err)
			}
			data, err := io.ReadAll(io.LimitReader(file, 32<<20+1))
			_ = file.Close()
			if err != nil {
				return nil, fmt.Errorf("read image %q: %w", header.Filename, err)
			}
			if len(data) > 32<<20 {
				return nil, fmt.Errorf("image %q is larger than 32 MB", header.Filename)
			}
			mime := strings.ToLower(strings.TrimSpace(strings.Split(header.Header.Get("Content-Type"), ";")[0]))
			if !strings.HasPrefix(mime, "image/") {
				mime = http.DetectContentType(data)
			}
			if !strings.HasPrefix(mime, "image/") {
				return nil, fmt.Errorf("file %q is not an image", header.Filename)
			}
			parts = append(parts, inlinePart(mime, base64.StdEncoding.EncodeToString(data)))
		}
	}
	return parts, nil
}

func sortedImageFileKeys(form *multipart.Form) []string {
	var keys []string
	for _, key := range []string{"image", "image[]", "images", "images[]"} {
		if len(form.File[key]) > 0 {
			keys = append(keys, key)
		}
	}
	for i := 0; ; i++ {
		found := false
		for _, prefix := range []string{"image", "images"} {
			key := prefix + "[" + strconv.Itoa(i) + "]"
			if len(form.File[key]) > 0 {
				keys = append(keys, key)
				found = true
			}
		}
		if !found {
			break
		}
	}
	return keys
}

func inlinePart(mime, data string) map[string]any {
	return map[string]any{"inlineData": map[string]any{"mimeType": mime, "data": data}}
}

// jsonImageParts reads image / images of a JSON request: a string (data URL,
// http(s) URL or bare base64), an object ({image_url}, {url}, {b64_json}) or
// an array of those.
func jsonImageParts(c *gin.Context, raw []byte) ([]map[string]any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value any
	if err := common.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("invalid image field: %w", err)
	}
	var items []any
	if list, ok := value.([]any); ok {
		items = list
	} else {
		items = []any{value}
	}
	var parts []map[string]any
	for _, item := range items {
		ref := imageRefString(item)
		if ref == "" {
			continue
		}
		part, err := imageRefPart(c, ref)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
	}
	return parts, nil
}

func imageRefString(item any) string {
	switch v := item.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		if s := imageRefString(v["image_url"]); s != "" {
			return s
		}
		for _, key := range []string{"url", "b64_json", "data"} {
			if s, ok := v[key].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func imageRefPart(c *gin.Context, ref string) (map[string]any, error) {
	if strings.HasPrefix(ref, "data:") {
		header, data, ok := strings.Cut(ref, ",")
		if !ok || !strings.Contains(header, ";base64") {
			return nil, errors.New("image data URLs must be base64")
		}
		mime := strings.TrimPrefix(strings.Split(header, ";")[0], "data:")
		if !strings.HasPrefix(mime, "image/") {
			return nil, errors.New("image data URL is not an image")
		}
		return inlinePart(mime, data), nil
	}
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		cached, err := service.LoadFileSource(c, types.NewURLFileSource(ref), "gemini_image_reference")
		if err != nil {
			return nil, fmt.Errorf("download reference image: %w", err)
		}
		data, err := cached.GetBase64Data()
		if err != nil {
			return nil, err
		}
		mime := strings.ToLower(cached.MimeType)
		if !strings.HasPrefix(mime, "image/") {
			return nil, errors.New("reference URL is not an image")
		}
		return inlinePart(mime, data), nil
	}
	decoded, err := base64.StdEncoding.DecodeString(ref)
	if err != nil {
		return nil, errors.New("image must be a URL, a data URL or base64")
	}
	mime := http.DetectContentType(decoded)
	if !strings.HasPrefix(mime, "image/") {
		return nil, errors.New("image base64 is not an image")
	}
	return inlinePart(mime, ref), nil
}

// imageRequestString reads a string member of the JSON body, or the field of
// the same name in a multipart form (edits).
func imageRequestString(c *gin.Context, raw []byte, formKey string) string {
	if len(raw) > 0 {
		var v string
		if common.Unmarshal(raw, &v) == nil {
			return strings.ToLower(strings.TrimSpace(v))
		}
	}
	if c != nil && c.Request != nil && c.Request.MultipartForm != nil {
		return strings.ToLower(strings.TrimSpace(firstFormValue(c.Request.MultipartForm, formKey)))
	}
	return ""
}

// applyNanoBanana3Output maps OpenAI background and output_format onto Nano
// Banana 3's imageConfig. Clients send these members by default, so values
// the model has no use for (webp, auto, …) are left out rather than refused.
// A transparent background needs PNG (Gemini answers a transparent JPEG with
// 400), so transparency wins over a JPEG output_format.
func applyNanoBanana3Output(imageConfig map[string]any, background, outputFormat string) {
	mime := ""
	switch outputFormat {
	case "png":
		mime = "image/png"
	case "jpeg", "jpg":
		mime = "image/jpeg"
	}
	switch background {
	case "transparent":
		imageConfig["background"] = "TRANSPARENT"
		mime = "image/png"
	case "opaque":
		imageConfig["background"] = "OPAQUE"
	}
	if mime != "" {
		imageConfig["imageOutputOptions"] = map[string]any{"mimeType": mime}
	}
}

// geminiImageShape maps OpenAI size / quality, and a -1k/-2k/-4k suffix on the
// requested model name, to Gemini's aspectRatio and imageSize, choosing the
// ratio from ratios. Without a size no aspect ratio is sent, so an edit keeps
// its input's shape.
func geminiImageShape(size, quality, originModel string, ratios []string) (aspectRatio, imageSize string, err error) {
	s := strings.ToLower(strings.TrimSpace(size))
	q := strings.ToLower(strings.TrimSpace(quality))
	switch s {
	case "", "auto":
	case "1k", "2k", "4k":
		imageSize = strings.ToUpper(s)
	default:
		if w, h, ok := parseImageDimensions(s); ok {
			aspectRatio = nearestAspectRatio(float64(w)/float64(h), ratios)
			long := max(w, h)
			switch {
			case long > 2048:
				imageSize = "4K"
			case long > 1024:
				imageSize = "2K"
			}
		} else if a, b, ok := parseAspectRatio(s); ok {
			aspectRatio = nearestAspectRatio(float64(a)/float64(b), ratios)
		} else {
			return "", "", fmt.Errorf("unsupported size %q: use WIDTHxHEIGHT, a ratio such as 16:9, or 1K / 2K / 4K", size)
		}
	}
	switch q {
	case "4k":
		imageSize = "4K"
	case "2k", "hd", "high":
		if imageSize == "" {
			imageSize = "2K"
		}
	case "1k":
		if imageSize == "" {
			imageSize = "1K"
		}
	}
	if imageSize == "" {
		m := strings.ToLower(originModel)
		switch {
		case strings.HasSuffix(m, "-4k"):
			imageSize = "4K"
		case strings.HasSuffix(m, "-2k"):
			imageSize = "2K"
		case strings.HasSuffix(m, "-1k"):
			imageSize = "1K"
		}
	}
	return aspectRatio, imageSize, nil
}

func parseImageDimensions(s string) (int, int, bool) {
	a, b, ok := strings.Cut(s, "x")
	if !ok {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(strings.TrimSpace(a))
	h, err2 := strconv.Atoi(strings.TrimSpace(b))
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func parseAspectRatio(s string) (int, int, bool) {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(strings.TrimSpace(a))
	h, err2 := strconv.Atoi(strings.TrimSpace(b))
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

func nearestAspectRatio(ratio float64, ratios []string) string {
	best, bestDiff := "1:1", math.Inf(1)
	for _, candidate := range ratios {
		a, b, _ := parseAspectRatio(candidate)
		diff := math.Abs(math.Log(ratio) - math.Log(float64(a)/float64(b)))
		if diff < bestDiff {
			best, bestDiff = candidate, diff
		}
	}
	return best
}

func geminiImageStateOf(c *gin.Context) *geminiImageState {
	if v, ok := c.Get(geminiImageStateKey); ok {
		if state, ok := v.(*geminiImageState); ok {
			return state
		}
	}
	return &geminiImageState{N: 1}
}

// doGeminiImageRequest sends the generateContent request once per image. With
// several images the successful replies are joined into one synthetic 200
// response (a JSON array of replies) for geminiImageHandler; when every call
// fails the first failure is returned as it came.
func (a *Adaptor) doGeminiImageRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	n := geminiImageStateOf(c).N
	if n <= 1 {
		return channel.DoApiRequest(a, c, info, requestBody)
	}
	body, err := io.ReadAll(requestBody)
	if err != nil {
		return nil, err
	}
	responses := make([]*http.Response, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			responses[i], errs[i] = channel.DoApiRequest(a, c, info, bytes.NewReader(body))
		}(i)
	}
	wg.Wait()

	var replies [][]byte
	var firstFailure *http.Response
	var firstErr error
	for i, resp := range responses {
		if errs[i] != nil {
			if firstErr == nil {
				firstErr = errs[i]
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			if firstFailure == nil {
				firstFailure = resp
			} else {
				service.CloseResponseBodyGracefully(resp)
			}
			continue
		}
		data, readErr := io.ReadAll(resp.Body)
		service.CloseResponseBodyGracefully(resp)
		if readErr != nil {
			if firstErr == nil {
				firstErr = readErr
			}
			continue
		}
		replies = append(replies, data)
	}
	if len(replies) == 0 {
		if firstFailure != nil {
			return firstFailure, nil
		}
		return nil, firstErr
	}
	if firstFailure != nil {
		service.CloseResponseBodyGracefully(firstFailure)
	}
	joined := []byte("[")
	joined = append(joined, bytes.Join(replies, []byte(","))...)
	joined = append(joined, ']')
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("X-Internal-Kind", geminiImageResponseKind)
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(joined)),
		ContentLength: int64(len(joined)),
	}, nil
}

var geminiImageBlockReasons = map[string]bool{
	"SAFETY": true, "RECITATION": true, "BLOCKLIST": true, "PROHIBITED_CONTENT": true, "SPII": true,
	"IMAGE_SAFETY": true, "IMAGE_PROHIBITED_CONTENT": true, "IMAGE_RECITATION": true, "IMAGE_OTHER": true,
}

// geminiImageHandler turns generateContent replies into an OpenAI image
// response. fileData image links are downloaded; with response_format "url"
// the link is returned as well when the upstream gave one.
func geminiImageHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	body, err := io.ReadAll(resp.Body)
	service.CloseResponseBodyGracefully(resp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	var rawReplies []map[string]any
	if resp.Header.Get("X-Internal-Kind") == geminiImageResponseKind {
		if err := common.Unmarshal(body, &rawReplies); err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
	} else {
		var reply map[string]any
		if err := common.Unmarshal(body, &reply); err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
		}
		rawReplies = []map[string]any{reply}
	}

	state := geminiImageStateOf(c)
	wantURL := state.ResponseFormat == "url"
	out := dto.ImageResponse{Created: common.GetTimestamp()}
	var usageSum dto.GeminiUsageMetadata
	hasUsage := false
	blocked := ""
	finish := ""
	for _, raw := range rawReplies {
		var urls []string
		rewriteGeminiFileImages(c, raw, &urls)
		data, err := common.Marshal(raw)
		if err != nil {
			continue
		}
		var reply dto.GeminiChatResponse
		if err := common.Unmarshal(data, &reply); err != nil {
			continue
		}
		info.ObserveResponseModel(firstString(raw, "modelVersion"))
		if reply.PromptFeedback != nil && reply.PromptFeedback.BlockReason != nil {
			blocked = *reply.PromptFeedback.BlockReason
		}
		if reply.HasUsageMetadata {
			hasUsage = true
			m := reply.UsageMetadata
			usageSum.PromptTokenCount += m.PromptTokenCount
			usageSum.CandidatesTokenCount += m.CandidatesTokenCount
			usageSum.ThoughtsTokenCount += m.ThoughtsTokenCount
			usageSum.TotalTokenCount += m.TotalTokenCount
			usageSum.CachedContentTokenCount += m.CachedContentTokenCount
		}
		urlIndex := 0
		for _, candidate := range reply.Candidates {
			if candidate.FinishReason != nil && *candidate.FinishReason != "" {
				finish = *candidate.FinishReason
				if geminiImageBlockReasons[finish] {
					blocked = finish
				}
			}
			for _, part := range candidate.Content.Parts {
				if part.Thought || part.InlineData == nil || !strings.HasPrefix(part.InlineData.MimeType, "image/") || part.InlineData.Data == "" {
					continue
				}
				image := dto.ImageData{B64Json: part.InlineData.Data}
				if wantURL {
					// The upstream link when there was one; otherwise a data
					// URL, which browsers and most clients display directly.
					if urlIndex < len(urls) {
						image.Url = urls[urlIndex]
					} else {
						image.Url = "data:" + part.InlineData.MimeType + ";base64," + part.InlineData.Data
					}
				}
				urlIndex++
				out.Data = append(out.Data, image)
			}
		}
	}

	if len(out.Data) == 0 {
		if blocked != "" {
			info.PerformanceBusinessRejection = true
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("Gemini refused to generate the image (%s)", blocked),
				types.ErrorCodePromptBlocked, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		reason := "no image in the Gemini reply"
		if finish != "" {
			reason += " (" + finish + ")"
		}
		return nil, types.NewOpenAIError(errors.New(reason), types.ErrorCodeEmptyResponse, http.StatusBadGateway)
	}
	info.UpdateImageCount(int64(len(out.Data)))

	jsonResponse, err := common.Marshal(out)
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeBadResponseBody)
	}
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write(jsonResponse)

	if !hasUsage {
		return &dto.Usage{PromptTokens: 1, TotalTokens: 1}, nil
	}
	usage := buildUsageFromGeminiMetadata(&usageSum, info.GetEstimatePromptTokens())
	return &usage, nil
}
