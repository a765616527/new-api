package plugins

import (
	"maps"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// beehua fork: DMC (LL2) relay behaviour of the dmc and doubao plugins.

func loadBuiltinPlugin(t *testing.T, key string) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := Source(key)
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().RegisterFactory(source, jsplugin.Options{Key: key})
	require.NoError(t, err)
	return plugin
}

func callHook(t *testing.T, plugin *jsplugin.LoadedPlugin, path []string, args ...any) map[string]any {
	t.Helper()
	var value any
	var err error
	if len(path) == 1 {
		value, err = plugin.Engine.Call(t.Context(), path[0], args...)
	} else {
		value, err = plugin.Engine.CallPath(t.Context(), path[0], path[1:], args...)
	}
	require.NoError(t, err)
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(encoded, &decoded))
	return decoded
}

func TestDMCUsageProfiles(t *testing.T) {
	plugin := loadBuiltinPlugin(t, "dmc")
	schema, examples := plugin.Meta.UsageForModel("magi-2")
	assert.Equal(t, []string{"seconds"}, slices.Sorted(maps.Keys(schema)))
	assert.Equal(t, "second", schema["seconds"].Unit)
	require.NotEmpty(t, examples)
	for _, model := range []string{"Super Vega 1.0-lite", "Super Vega 1.5-pro"} {
		schema, examples = plugin.Meta.UsageForModel(model)
		assert.Equal(t, []string{"image_overage", "input_seconds", "output_seconds", "resolution", "video_input"}, slices.Sorted(maps.Keys(schema)), model)
		require.NotEmpty(t, examples, model)
		assert.EqualValues(t, 1, examples[0].Facts["output_seconds"], model)
	}
}

func TestDMCSuperVegaTask(t *testing.T) {
	plugin := loadBuiltinPlugin(t, "dmc")
	body := map[string]any{
		"model":  "Super Vega 1.0-pro",
		"Prompt": "slow push in",
		"FileInfos": []any{
			map[string]any{"Type": "Url", "Category": "Image", "Url": "https://example.com/1.png", "Usage": "Reference"},
			map[string]any{"Type": "Url", "Category": "Video", "Url": "https://example.com/v.mp4", "Usage": "Reference"},
		},
		"OutputConfig": map[string]any{"Resolution": "1080P", "Duration": -1},
	}
	intent := callHook(t, plugin, []string{"native", "createVega"}, map[string]any{"body": map[string]any{"kind": "json", "value": body}})
	driver := map[string]any{"model": "Super Vega 1.0-pro", "upstreamModel": "Super Vega 1.0-pro", "requestBody": intent["requestBody"], "baseUrl": "https://dmc.example", "apiKey": "k"}

	// Duration -1 and a reference video of unknown length reserve the model's limits.
	assert.Equal(t, map[string]any{"resolution": "1080P", "video_input": "video", "output_seconds": float64(15), "input_seconds": float64(15), "image_overage": float64(0)},
		callHook(t, plugin, []string{"extractUsage"}, driver))
	submit := callHook(t, plugin, []string{"buildSubmitRequest"}, driver)
	assert.Equal(t, "https://dmc.example/super-vega/tasks", submit["url"])
	assert.NotEmpty(t, submit["headers"].(map[string]any)["User-Agent"])
	created := callHook(t, plugin, []string{"parseSubmitResponse"}, driver, map[string]any{"body": map[string]any{"TaskId": "up-1"}})
	assert.Equal(t, "up-1", created["taskId"])
	assert.Equal(t, map[string]any{"endpoint": "vega"}, created["state"])

	query := map[string]any{"taskId": "up-1", "model": "Super Vega 1.0-pro", "baseUrl": "https://dmc.example", "apiKey": "k", "state": created["state"]}
	assert.Equal(t, "https://dmc.example/super-vega/tasks/up-1", callHook(t, plugin, []string{"buildQueryRequest"}, query)["url"])
	done := map[string]any{"Response": map[string]any{"Status": "FINISH", "TaskId": "up-1", "AigcVideoTask": map[string]any{
		"Status": "FINISH", "ErrCode": 0, "TaskId": "up-1",
		"Input": map[string]any{"OutputConfig": map[string]any{"Resolution": "1080P"}},
		"Output": map[string]any{
			"FileInfos": []any{
				map[string]any{"UsageType": "", "FileUrl": "/v1/tasks/up-1/artifacts/video/content"},
				map[string]any{"UsageType": "last_frame_url", "FileUrl": "/v1/tasks/up-1/artifacts/last_frame/content"},
			},
			"Usage": map[string]any{"OutputSeconds": 7, "InputSeconds": 6, "InputImageCount": 7},
		},
	}}}
	result := callHook(t, plugin, []string{"parseTaskResult"}, query, done)
	assert.Equal(t, "SUCCESS", result["status"])
	assert.Equal(t, "https://dmc.example/v1/tasks/up-1/artifacts/video/content", result["url"])
	assert.Equal(t, map[string]any{"resolution": "1080P", "output_seconds": float64(7), "input_seconds": float64(6), "image_overage": float64(2)},
		callHook(t, plugin, []string{"extractUsageOnComplete"}, map[string]any{}, result, done))

	content := callHook(t, plugin, []string{"buildContentRequest"}, map[string]any{"data": done, "artifactKey": "last_frame", "baseUrl": "https://dmc.example/", "apiKey": "k", "clientRequest": map[string]any{"method": "GET"}})
	assert.Equal(t, "https://dmc.example/v1/tasks/up-1/artifacts/last_frame/content", content["url"])
	assert.Equal(t, "Bearer k", content["headers"].(map[string]any)["Authorization"])
	assert.Nil(t, content["credentialless"])

	status := callHook(t, plugin, []string{"native", "vegaStatus"},
		map[string]any{"artifacts": map[string]any{"video": map[string]any{"url": "https://gw.example/v"}}},
		map[string]any{"task_id": "task_pub", "status": "SUCCESS", "data": done})
	response := status["Response"].(map[string]any)
	assert.Equal(t, "task_pub", response["TaskId"])
	files := response["AigcVideoTask"].(map[string]any)["Output"].(map[string]any)["FileInfos"].([]any)
	// The last frame has no gateway address here, so it is left out rather than leaking DMC's path.
	require.Len(t, files, 1)
	assert.Equal(t, "https://gw.example/v", files[0].(map[string]any)["FileUrl"])
}

func TestDMCMagiArkEntryKeepsItsQueryPath(t *testing.T) {
	plugin := loadBuiltinPlugin(t, "dmc")
	body := map[string]any{
		"model": "magi-2", "duration": 6, "ratio": "16:9",
		"content": []any{
			map[string]any{"type": "text", "text": "dawn to dusk"},
			map[string]any{"type": "image_url", "role": "first_frame", "image_url": map[string]any{"url": "https://example.com/a.png"}},
		},
	}
	intent := callHook(t, plugin, []string{"native", "createMagiArk"}, map[string]any{"body": map[string]any{"kind": "json", "value": body}})
	driver := map[string]any{"model": "magi-2", "upstreamModel": "magi-2", "requestBody": intent["requestBody"], "baseUrl": "https://dmc.example", "apiKey": "k"}
	assert.Equal(t, map[string]any{"seconds": float64(6)}, callHook(t, plugin, []string{"extractUsage"}, driver))
	assert.Equal(t, "https://dmc.example/miga/compatible/ark/api/v3/contents/generations/tasks", callHook(t, plugin, []string{"buildSubmitRequest"}, driver)["url"])
	created := callHook(t, plugin, []string{"parseSubmitResponse"}, driver, map[string]any{"body": map[string]any{"id": "task_b"}})
	query := map[string]any{"taskId": "task_b", "model": "magi-2", "baseUrl": "https://dmc.example", "apiKey": "k", "state": created["state"]}
	assert.Equal(t, "https://dmc.example/miga/compatible/ark/api/v3/contents/generations/tasks/task_b", callHook(t, plugin, []string{"buildQueryRequest"}, query)["url"])

	_, err := plugin.Engine.CallPath(t.Context(), "native", []string{"createMagi"}, map[string]any{"body": map[string]any{"kind": "json", "value": map[string]any{
		"model": "magi-2", "duration": 3, "aspectRatio": "16:9", "parts": []any{map[string]any{"type": "text", "text": "x"}},
	}}})
	require.Error(t, err)
}

func TestDoubaoRelayRelativeArtifacts(t *testing.T) {
	plugin := loadBuiltinPlugin(t, "doubao")
	done := map[string]any{"id": "cgt-1", "status": "succeeded", "duration": 5, "resolution": "720p",
		"content": map[string]any{"video_url": "/v1/tasks/task_x/artifacts/video/content"}}

	result := callHook(t, plugin, []string{"parseTaskResult"}, map[string]any{"baseUrl": "https://relay.example/seedance"}, done)
	assert.Equal(t, "https://relay.example/v1/tasks/task_x/artifacts/video/content", result["url"])
	// No usage in the reply: tokens follow the delivered duration at the tier size.
	assert.Equal(t, map[string]any{"resolution": "720p", "tokens": float64(108000)},
		callHook(t, plugin, []string{"extractUsageOnComplete"}, map[string]any{"model": "doubao-seedance-2-0"}, result, done))

	content := callHook(t, plugin, []string{"buildContentRequest"}, map[string]any{"data": done, "artifactKey": "video", "baseUrl": "https://relay.example/seedance", "apiKey": "k", "clientRequest": map[string]any{"method": "GET"}})
	assert.Equal(t, "https://relay.example/v1/tasks/task_x/artifacts/video/content", content["url"])
	assert.Equal(t, "Bearer k", content["headers"].(map[string]any)["Authorization"])

	status := callHook(t, plugin, []string{"native", "taskStatus"},
		map[string]any{"artifacts": map[string]any{"video": map[string]any{"url": "https://gw.example/v"}}},
		map[string]any{"task_id": "task_pub", "status": "SUCCESS", "data": done})
	assert.Equal(t, "https://gw.example/v", status["content"].(map[string]any)["video_url"])

	// Ark's own signed links are passed through untouched.
	ark := map[string]any{"id": "cgt-2", "status": "succeeded", "content": map[string]any{"video_url": "https://ark.example/v.mp4"}}
	status = callHook(t, plugin, []string{"native", "taskStatus"}, map[string]any{"artifacts": map[string]any{}}, map[string]any{"task_id": "t", "status": "SUCCESS", "data": ark})
	assert.Equal(t, "https://ark.example/v.mp4", status["content"].(map[string]any)["video_url"])
}

func TestAlibabaRelayRelativeArtifacts(t *testing.T) {
	plugin := loadBuiltinPlugin(t, "alibaba")
	done := map[string]any{"output": map[string]any{"task_id": "up-1", "task_status": "SUCCEEDED",
		"video_url": "/v1/tasks/up-1/artifacts/video/content", "last_frame_url": "/v1/tasks/up-1/artifacts/last_frame/content"}}
	query := map[string]any{"model": "happywan", "upstreamModel": "happywan", "baseUrl": "https://relay.example/ali", "apiKey": "k"}
	assert.Equal(t, "https://relay.example/v1/tasks/up-1/artifacts/video/content", callHook(t, plugin, []string{"parseTaskResult"}, query, done)["url"])
	content := callHook(t, plugin, []string{"buildContentRequest"}, map[string]any{"data": done, "artifactKey": "video", "baseUrl": "https://relay.example/ali", "apiKey": "k", "clientRequest": map[string]any{"method": "GET"}})
	assert.Equal(t, "https://relay.example/v1/tasks/up-1/artifacts/video/content", content["url"])
	assert.Equal(t, "Bearer k", content["headers"].(map[string]any)["Authorization"])
	status := callHook(t, plugin, []string{"native", "taskStatus"},
		map[string]any{"artifacts": map[string]any{"video": map[string]any{"url": "https://gw.example/v"}}},
		map[string]any{"task_id": "task_pub", "status": "SUCCESS", "data": done})
	output := status["output"].(map[string]any)
	assert.Equal(t, "https://gw.example/v", output["video_url"])
	assert.Equal(t, "task_pub", output["task_id"])
	assert.NotContains(t, output, "last_frame_url")
}
