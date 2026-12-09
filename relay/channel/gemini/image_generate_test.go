package gemini

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiImageShape(t *testing.T) {
	cases := []struct {
		size, quality, model string
		aspect, imageSize    string
	}{
		{"", "", "gemini-3-pro-image-preview", "", ""},
		{"auto", "", "nano-banana-pro-2k", "", "2K"},
		{"1024x1024", "", "", "1:1", ""},
		{"1792x1024", "", "", "16:9", "2K"},
		{"1024x1536", "", "", "2:3", "2K"},
		{"4096x2304", "", "", "16:9", "4K"},
		{"2048x2048", "", "nano-banana-pro-4k", "1:1", "2K"},
		{"16:9", "hd", "", "16:9", "2K"},
		{"2K", "", "", "", "2K"},
		{"1000x1333", "", "", "3:4", "2K"},
		{"", "4k", "", "", "4K"},
		{"", "", "nano-banana-pro-4K", "", "4K"},
	}
	for _, tc := range cases {
		aspect, size, err := geminiImageShape(tc.size, tc.quality, tc.model, geminiImageAspectRatios)
		require.NoError(t, err, tc)
		require.Equal(t, tc.aspect, aspect, tc)
		require.Equal(t, tc.imageSize, size, tc)
	}
	_, _, err := geminiImageShape("big", "", "", geminiImageAspectRatios)
	require.Error(t, err)
}

func TestNanoBanana3Ratios(t *testing.T) {
	// A long banner falls back to 21:9 on earlier models and gets 4:1 on Nano Banana 3.
	aspect, _, err := geminiImageShape("2048x512", "", "", aspectRatiosFor(false))
	require.NoError(t, err)
	require.Equal(t, "21:9", aspect)
	aspect, _, err = geminiImageShape("2048x512", "", "", aspectRatiosFor(isNanoBanana3("gemini-nano-banana-3")))
	require.NoError(t, err)
	require.Equal(t, "4:1", aspect)
	aspect, _, err = geminiImageShape("1:8", "", "", aspectRatiosFor(true))
	require.NoError(t, err)
	require.Equal(t, "1:8", aspect)

	require.True(t, isNanoBanana3("gemini-nano-banana-3"))
	require.True(t, isNanoBanana3("nano-banana-3-4k"))
	require.False(t, isNanoBanana3("gemini-nano-banana-2.1"))
	require.True(t, isGeminiImageModel("gemini-nano-banana-3"))
}

func TestApplyNanoBanana3Output(t *testing.T) {
	cases := []struct {
		background, outputFormat string
		want                     map[string]any
	}{
		{"", "", map[string]any{}},
		{"auto", "webp", map[string]any{}},
		{"transparent", "", map[string]any{"background": "TRANSPARENT", "imageOutputOptions": map[string]any{"mimeType": "image/png"}}},
		{"transparent", "jpeg", map[string]any{"background": "TRANSPARENT", "imageOutputOptions": map[string]any{"mimeType": "image/png"}}},
		{"opaque", "jpeg", map[string]any{"background": "OPAQUE", "imageOutputOptions": map[string]any{"mimeType": "image/jpeg"}}},
		{"", "png", map[string]any{"imageOutputOptions": map[string]any{"mimeType": "image/png"}}},
	}
	for _, tc := range cases {
		got := map[string]any{}
		applyNanoBanana3Output(got, tc.background, tc.outputFormat)
		require.Equal(t, tc.want, got, tc)
	}
}

func TestIsGeminiImageModel(t *testing.T) {
	require.True(t, isGeminiImageModel("gemini-3-pro-image-preview"))
	require.True(t, isGeminiImageModel("gemini-nano-banana-2.1"))
	require.True(t, isGeminiImageModel("gemini-3.1-flash-image-preview"))
	require.True(t, isGeminiImageModel("nano-banana-pro"))
	require.False(t, isGeminiImageModel("imagen-4.0-generate-001"))
	require.False(t, isGeminiImageModel("gemini-3-flash-preview"))
}

func TestTextOnlyRepeatsLinks(t *testing.T) {
	link := "https://pub-abc.r2.dev/x/1.jpeg"
	require.True(t, textOnlyRepeatsLinks(link, []string{link}))
	require.True(t, textOnlyRepeatsLinks("![image]("+link+")", []string{link}))
	require.True(t, textOnlyRepeatsLinks("\n\n![图片]("+link+")\n", []string{link}))
	require.False(t, textOnlyRepeatsLinks("Here is your ring: "+link, []string{link}))
	require.False(t, textOnlyRepeatsLinks("no link here", []string{link}))
}

func TestGeminiPartFileImage(t *testing.T) {
	uri, mime, key := geminiPartFileImage(map[string]any{"file_data": map[string]any{"file_uri": "https://a.b/c.jpg", "mime_type": "image/jpeg"}})
	require.Equal(t, "https://a.b/c.jpg", uri)
	require.Equal(t, "image/jpeg", mime)
	require.Equal(t, "file_data", key)

	uri, _, _ = geminiPartFileImage(map[string]any{"fileData": map[string]any{"fileUri": "gs://bucket/c.jpg", "mimeType": "image/jpeg"}})
	require.Empty(t, uri)
	uri, _, _ = geminiPartFileImage(map[string]any{"fileData": map[string]any{"fileUri": "https://www.youtube.com/watch?v=x", "mimeType": "video/mp4"}})
	require.Empty(t, uri)
	uri, _, _ = geminiPartFileImage(map[string]any{"fileData": map[string]any{"fileUri": "https://a.b/c"}})
	require.Equal(t, "https://a.b/c", uri)
}

func TestJSONImageParts(t *testing.T) {
	png := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	parts, err := jsonImageParts(nil, []byte(`["data:image/png;base64,`+png+`", {"image_url": {"url": "data:image/jpeg;base64,`+png+`"}}, {"b64_json": "`+png+`"}]`))
	require.NoError(t, err)
	require.Len(t, parts, 3)
	require.Equal(t, "image/png", parts[0]["inlineData"].(map[string]any)["mimeType"])
	require.Equal(t, "image/jpeg", parts[1]["inlineData"].(map[string]any)["mimeType"])
	require.Equal(t, "image/png", parts[2]["inlineData"].(map[string]any)["mimeType"])

	_, err = jsonImageParts(nil, []byte(`"not base64 !!"`))
	require.Error(t, err)
	parts, err = jsonImageParts(nil, []byte(`null`))
	require.NoError(t, err)
	require.Empty(t, parts)
}
