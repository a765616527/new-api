// beehua fork: DMC (LL2) video models that only DMC serves, at DMC's own paths
// (zy7iohi7at.apifox.cn): magi-2 through its native and Ark-compatible entries,
// and Super Vega. Results are paths on DMC's origin that need the channel key;
// clients get the gateway's signed artifact addresses instead.

const MAGI_MODELS = ["magi-2"];
// Longest output duration and the reference-video seconds reserved at submit
// (settled to Output.Usage after success).
const VEGA_MODELS = {
  "Super Vega 1.0-lite": { maxDuration: 15, maxInputSeconds: 15 },
  "Super Vega 1.0-pro": { maxDuration: 15, maxInputSeconds: 15 },
  "Super Vega 1.0-pro-fast": { maxDuration: 15, maxInputSeconds: 15 },
  "Super Vega 1.0-pro-mini": { maxDuration: 15, maxInputSeconds: 15 },
  "Super Vega 1.5-pro": { maxDuration: 30, maxInputSeconds: 30 },
};
const VEGA_RESOLUTIONS = ["480P", "720P", "768P", "1080P", "2K", "4K"];
const RATIOS = ["21:9", "16:9", "4:3", "1:1", "3:4", "9:16"];
// Super Vega bills images from the sixth on.
const VEGA_FREE_IMAGES = 5;
const USER_AGENT = "new-api";

const MAGI_USAGE_SCHEMA = {
  seconds: { type: "number", unit: "second", description: { en: "Video generation unit price", zh: "视频生成单价" } },
};
const VEGA_USAGE_SCHEMA = {
  resolution: {
    enum: VEGA_RESOLUTIONS,
    description: { en: "Output video resolution", zh: "输出视频分辨率" },
    enumLabels: VEGA_RESOLUTIONS.reduce(function (labels, value) {
      labels[value] = { en: value, zh: value };
      return labels;
    }, {}),
  },
  video_input: {
    enum: ["none", "video"],
    description: { en: "Whether reference video is supplied", zh: "是否带参考视频" },
    enumLabels: { none: { en: "No reference video", zh: "无参考视频" }, video: { en: "Reference video", zh: "有参考视频" } },
  },
  output_seconds: { type: "number", unit: "second", description: { en: "Output video unit price", zh: "成片单价" } },
  input_seconds: { type: "number", unit: "second", description: { en: "Reference video unit price", zh: "参考视频单价" } },
  image_overage: { type: "number", unit: "count", description: { en: "Images beyond the fifth", zh: "第 6 张起的图片" } },
};

function vegaFacts(resolution, videoInput, outputSeconds, inputSeconds, imageOverage) {
  return { resolution: resolution, video_input: videoInput, output_seconds: outputSeconds, input_seconds: inputSeconds, image_overage: imageOverage };
}

const VEGA_EXAMPLES = [
  { label: "720P · 每秒", facts: vegaFacts("720P", "none", 1, 0, 0) },
  { label: "480P · 每秒", facts: vegaFacts("480P", "none", 1, 0, 0) },
  { label: "1080P · 每秒", facts: vegaFacts("1080P", "none", 1, 0, 0) },
  { label: "2K · 每秒", facts: vegaFacts("2K", "none", 1, 0, 0) },
  { label: "4K · 每秒", facts: vegaFacts("4K", "none", 1, 0, 0) },
  { label: "720P · 带参考视频 · 每秒（成片和参考视频秒数都计）", facts: vegaFacts("720P", "video", 1, 0, 0) },
  { label: "第 6 张起每张图", facts: vegaFacts("720P", "none", 0, 0, 1) },
];
const MAGI_EXAMPLES = [
  { label: "1080p · 每秒", facts: { seconds: 1 } },
  { label: "1080p · 5 秒", facts: { seconds: 5 } },
];

export const meta = {
  apiVersion: 1,
  key: "dmc",
  name: "DMC Video",
  icon: "text:DM",
  description: {
    en: "magi-2 and Super Vega video generation through DMC",
    zh: "通过 DMC 生成 magi-2、Super Vega 视频",
  },
  version: "1.0.0",
  author: { name: "beehua" },
  models: MAGI_MODELS.concat(Object.keys(VEGA_MODELS)),
  fetchMode: "per_task",
  upstreams: ["vendor"],
  // Fallback for a channel alias that resolves to more than one model.
  usageSchema: VEGA_USAGE_SCHEMA,
  usageExamples: VEGA_EXAMPLES,
  usageProfiles: [
    { models: MAGI_MODELS, schema: MAGI_USAGE_SCHEMA, examples: MAGI_EXAMPLES },
    { models: Object.keys(VEGA_MODELS), schema: VEGA_USAGE_SCHEMA, examples: VEGA_EXAMPLES },
  ],
  routes: [
    { method: "POST", path: "/miga/v2/generations", type: "submit", decode: "createMagi", render: "magiCreated", models: MAGI_MODELS },
    { method: "GET", path: "/miga/v2/generations/:task_id", type: "query", render: "magiStatus" },
    { method: "POST", path: "/miga/compatible/ark/api/v3/contents/generations/tasks", type: "submit", decode: "createMagiArk", render: "arkCreated", models: MAGI_MODELS },
    { method: "GET", path: "/miga/compatible/ark/api/v3/contents/generations/tasks/:task_id", type: "query", render: "arkStatus" },
    { method: "POST", path: "/super-vega/tasks", type: "submit", decode: "createVega", render: "vegaCreated", models: Object.keys(VEGA_MODELS) },
    { method: "GET", path: "/super-vega/tasks/:task_id", type: "query", render: "vegaStatus" },
  ],
};

function trimmed(value) {
  return String(value === undefined || value === null ? "" : value).trim();
}

function plainObject(value) {
  return value && typeof value === "object" && !Array.isArray(value) ? value : null;
}

function isVega(model) {
  return Object.prototype.hasOwnProperty.call(VEGA_MODELS, trimmed(model));
}

function vegaProfile(model) {
  return VEGA_MODELS[trimmed(model)] || VEGA_MODELS["Super Vega 1.5-pro"];
}

function nativeBody(ctx) {
  if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
  const body = plainObject(ctx.body.value);
  if (!body) throw new Error("request body must be an object");
  if (!trimmed(body.model)) throw new Error("model is required");
  return body;
}

function magiDuration(value) {
  const duration = Number(value);
  if (!Number.isInteger(duration) || duration < 4 || duration > 30) throw new Error("duration must be an integer from 4 to 30");
  return duration;
}

function checkRatio(value, name) {
  if (!RATIOS.includes(trimmed(value))) throw new Error(name + " must be one of " + RATIOS.join(", "));
}

function vegaOutputConfig(body) {
  const config = plainObject(body.OutputConfig);
  if (!config) throw new Error("OutputConfig is required");
  if (!VEGA_RESOLUTIONS.includes(trimmed(config.Resolution))) throw new Error("OutputConfig.Resolution must be one of " + VEGA_RESOLUTIONS.join(", "));
  if (config.Duration !== undefined && config.Duration !== null) {
    const duration = Number(config.Duration);
    if (!(duration === -1 || (Number.isFinite(duration) && duration > 0))) throw new Error("OutputConfig.Duration must be positive or -1");
  }
  return config;
}

function vegaFiles(body) {
  if (body.FileInfos === undefined || body.FileInfos === null) return [];
  if (!Array.isArray(body.FileInfos)) throw new Error("FileInfos must be an array");
  return body.FileInfos.filter(plainObject);
}

// Which DMC entry a task was created on; persisted as plugin state.
function endpointOf(ctx) {
  const state = plainObject(ctx && ctx.state) || {};
  if (state.endpoint) return state.endpoint;
  const req = plainObject(ctx && ctx.requestBody) || {};
  if (req.endpoint) return req.endpoint;
  return isVega((ctx && (ctx.upstreamModel || ctx.model)) || req.model) ? "vega" : "magi";
}

const SUBMIT_PATHS = { magi: "/miga/v2/generations", ark: "/miga/compatible/ark/api/v3/contents/generations/tasks", vega: "/super-vega/tasks" };

function headers(ctx, json) {
  const result = { Accept: "application/json", Authorization: ctx.authHeader || "Bearer " + ctx.apiKey, "User-Agent": USER_AGENT };
  if (json) result["Content-Type"] = "application/json";
  return result;
}

function relativePath(url) {
  return /^\/[^/]/.test(trimmed(url));
}

function baseOrigin(baseUrl) {
  const match = /^(https?:\/\/[^/?#]+)/i.exec(trimmed(baseUrl));
  if (!match) throw new Error("channel base URL is not absolute");
  return match[1];
}

function absolute(ctx, url) {
  if (!relativePath(url)) return trimmed(url);
  return ctx && trimmed(ctx.baseUrl) ? baseOrigin(ctx.baseUrl) + trimmed(url) : "";
}

function vegaTask(body) {
  const response = plainObject(plainObject(body) && body.Response);
  return response ? plainObject(response.AigcVideoTask) : null;
}

function vegaFileInfos(body) {
  const task = vegaTask(body);
  const output = plainObject(task && task.Output) || {};
  return Array.isArray(output.FileInfos) ? output.FileInfos.filter(plainObject) : [];
}

// Artifact key → DMC path or URL, from the stored query snapshot.
function artifactURLs(data) {
  const urls = {};
  const body = plainObject(data) || {};
  if (body.Response) {
    for (const file of vegaFileInfos(body)) {
      const usage = trimmed(file.UsageType);
      if (usage === "" && trimmed(file.FileUrl) && !urls.video) urls.video = trimmed(file.FileUrl);
      if (usage === "last_frame_url" && trimmed(file.FileUrl)) urls.last_frame = trimmed(file.FileUrl);
    }
    return urls;
  }
  const output = plainObject(body.output);
  if (output && trimmed(output.videoUrl)) urls.video = trimmed(output.videoUrl);
  const content = plainObject(body.content);
  if (content && trimmed(content.video_url)) urls.video = trimmed(content.video_url);
  return urls;
}

function gatewayURL(ctx, key, url) {
  if (!relativePath(url)) return url;
  const artifact = (ctx.artifacts || {})[key];
  return artifact && trimmed(artifact.url) ? artifact.url : null;
}

export const native = {
  // magi-2's own bodies, sent as is for DMC to check the rest.
  createMagi: function (ctx) {
    const body = nativeBody(ctx);
    if (!Array.isArray(body.parts) || !body.parts.length) throw new Error("parts is required");
    magiDuration(body.duration);
    checkRatio(body.aspectRatio, "aspectRatio");
    const reference = body.parts.some((part) => plainObject(part) && part.type !== "text");
    return { kind: "submit", model: trimmed(body.model), action: reference ? "image_to_video" : "text_to_video", requestBody: { model: trimmed(body.model), endpoint: "magi", vendorBody: body } };
  },
  createMagiArk: function (ctx) {
    const body = nativeBody(ctx);
    if (body.callback_url !== undefined && body.callback_url !== null) throw new Error("callback_url is not supported; query the task instead");
    if (!Array.isArray(body.content) || !body.content.length) throw new Error("content is required");
    magiDuration(body.duration);
    checkRatio(body.ratio, "ratio");
    return { kind: "submit", model: trimmed(body.model), action: "image_to_video", requestBody: { model: trimmed(body.model), endpoint: "ark", vendorBody: body } };
  },
  createVega: function (ctx) {
    const body = nativeBody(ctx);
    if (!isVega(body.model)) throw new Error("model must be one of " + Object.keys(VEGA_MODELS).join(", "));
    vegaOutputConfig(body);
    const files = vegaFiles(body);
    if (!files.length && !trimmed(body.Prompt)) throw new Error("Prompt is required without FileInfos");
    return { kind: "submit", model: trimmed(body.model), action: files.length ? "image_to_video" : "text_to_video", requestBody: { model: trimmed(body.model), endpoint: "vega", vendorBody: body } };
  },
  magiCreated: function (ctx, task) {
    return Object.assign({}, plainObject(task.data) || {}, { id: task.task_id });
  },
  arkCreated: function (ctx, task) {
    return Object.assign({}, plainObject(task.data) || {}, { id: task.task_id });
  },
  vegaCreated: function (ctx, task) {
    const data = plainObject(task.data) || {};
    return { TaskId: task.task_id, model: trimmed(data.model) || task.model };
  },
  // magi-2's native query reply. Before the first poll the task holds the
  // create reply, {id}, which has no status yet.
  magiStatus: function (ctx, task) {
    const data = plainObject(task.data) || {};
    const output = Object.assign({}, data, { id: task.task_id });
    if (typeof output.status !== "string") output.status = task.status === "IN_PROGRESS" ? "processing" : "queued";
    if (task.status === "FAILURE" && (output.status === "queued" || output.status === "processing")) {
      output.status = "failed";
      output.error = { code: "task_failed", message: task.fail_reason || "task failed" };
    }
    const result = plainObject(output.output);
    if (result && result.videoUrl) output.output = Object.assign({}, result, { videoUrl: gatewayURL(ctx, "video", trimmed(result.videoUrl)) });
    return output;
  },
  arkStatus: function (ctx, task) {
    const data = plainObject(task.data) || {};
    const output = Object.assign({}, data, { id: task.task_id });
    if (typeof output.status !== "string") output.status = task.status === "IN_PROGRESS" ? "running" : "queued";
    if (task.status === "FAILURE" && (output.status === "queued" || output.status === "running")) {
      output.status = "failed";
      output.error = { code: "InternalServiceError", message: task.fail_reason || "task failed" };
    }
    const content = plainObject(output.content);
    if (content && content.video_url) {
      const url = gatewayURL(ctx, "video", trimmed(content.video_url));
      const replaced = Object.assign({}, content);
      if (url) replaced.video_url = url;
      else delete replaced.video_url;
      output.content = replaced;
    }
    return output;
  },
  // Super Vega's query reply; the task ids it carries become the gateway's.
  vegaStatus: function (ctx, task) {
    const data = plainObject(task.data) || {};
    const response = plainObject(data.Response);
    if (!response || !plainObject(response.AigcVideoTask)) {
      const pending = { TaskId: task.task_id, model: trimmed(data.model) || task.model };
      if (task.status === "FAILURE") {
        pending.Response = { Status: "FINISH", TaskId: task.task_id, TaskType: "AigcVideoTask", AigcVideoTask: { Status: "FINISH", ErrCode: 1, Message: task.fail_reason || "task failed", TaskId: task.task_id } };
      }
      return pending;
    }
    const current = Object.assign({}, response.AigcVideoTask, { TaskId: task.task_id });
    if (task.status === "FAILURE" && current.Status !== "FINISH") {
      current.Status = "FINISH";
      current.ErrCode = 1;
      current.Message = task.fail_reason || "task failed";
    }
    const output = plainObject(current.Output);
    if (output && Array.isArray(output.FileInfos)) {
      const files = [];
      for (const file of output.FileInfos) {
        if (!plainObject(file)) continue;
        const key = trimmed(file.UsageType) === "last_frame_url" ? "last_frame" : "video";
        const url = gatewayURL(ctx, key, trimmed(file.FileUrl));
        if (url) files.push(Object.assign({}, file, { FileUrl: url }));
      }
      current.Output = Object.assign({}, output, { FileInfos: files });
    }
    const status = task.status === "FAILURE" ? "FINISH" : response.Status;
    return Object.assign({}, data, { Response: Object.assign({}, response, { Status: status, TaskId: task.task_id, AigcVideoTask: current }) });
  },
  error: function (ctx, error) {
    if (String(ctx.path || "").indexOf("/compatible/ark/") >= 0) {
      return { error: { code: error.httpStatus === 404 ? "NotFound" : error.httpStatus >= 500 ? "InternalServiceError" : "InvalidParameter", message: error.message } };
    }
    const code = error.httpStatus === 404 ? "task_not_found" : error.httpStatus >= 500 ? "internal_error" : "invalid_request";
    return { code: code, message: error.message };
  },
};

export function buildSubmitRequest(ctx) {
  const req = ctx.requestBody || {};
  const endpoint = endpointOf(ctx);
  const body = Object.assign({}, req.vendorBody || {}, { model: ctx.upstreamModel || req.model });
  let action = "text_to_video";
  if (endpoint === "vega") action = vegaFiles(body).length ? "image_to_video" : "text_to_video";
  else if (endpoint === "ark") action = "image_to_video";
  else if (Array.isArray(body.parts) && body.parts.some((part) => plainObject(part) && part.type !== "text")) action = "image_to_video";
  return { url: ctx.baseUrl + SUBMIT_PATHS[endpoint], method: "POST", headers: headers(ctx, true), body: body, action: action };
}

export function parseSubmitResponse(ctx, resp) {
  const body = plainObject(resp.body) || {};
  const endpoint = endpointOf(ctx);
  const taskId = trimmed(endpoint === "vega" ? body.TaskId : body.id);
  if (!taskId) {
    const error = plainObject(body.error);
    throw new Error(trimmed((error && error.message) || body.message) || "missing task id");
  }
  return { taskId: taskId, taskData: body, state: { endpoint: endpoint } };
}

export function extractUsage(ctx) {
  if (ctx.usagePurpose === "billing_ratios") return null;
  const req = ctx.requestBody || {};
  const body = req.vendorBody || {};
  const model = ctx.upstreamModel || req.model;
  if (!isVega(model)) return { seconds: magiDuration(body.duration) };
  const profile = vegaProfile(model);
  const config = vegaOutputConfig(body);
  const files = vegaFiles(body);
  const requested = Number(config.Duration);
  const hasVideo = files.some((file) => file.Category === "Video");
  const images = files.filter((file) => file.Category === "Image").length;
  // Duration -1 or absent leaves the length to the model: reserve its longest.
  // Reference video length is unknown at submit: reserve the model's limit.
  return {
    resolution: trimmed(config.Resolution),
    video_input: hasVideo ? "video" : "none",
    output_seconds: Number.isFinite(requested) && requested > 0 ? requested : profile.maxDuration,
    input_seconds: hasVideo ? profile.maxInputSeconds : 0,
    image_overage: Math.max(0, images - VEGA_FREE_IMAGES),
  };
}

export function buildQueryRequest(ctx) {
  const endpoint = endpointOf(ctx);
  return { url: ctx.baseUrl + SUBMIT_PATHS[endpoint] + "/" + encodeURIComponent(ctx.taskId), method: "GET", headers: headers(ctx, false) };
}

export function parseTaskResult(ctx, body) {
  body = plainObject(body) || {};
  if (endpointOf(ctx) === "vega" || body.Response) {
    const task = vegaTask(body);
    if (!task || !trimmed(task.Status)) return { status: "QUEUED", progress: "10%" };
    if (task.Status === "PROCESSING") {
      const progress = Number(task.Progress);
      return { status: "IN_PROGRESS", progress: Number.isFinite(progress) && progress > 0 ? Math.min(99, Math.round(progress)) + "%" : "50%" };
    }
    if (task.Status === "FINISH") {
      if (Number(task.ErrCode) !== 0) return { status: "FAILURE", progress: "100%", reason: trimmed(task.Message) || "task failed" };
      const url = artifactURLs(body).video;
      if (!url) return { status: "FAILURE", progress: "100%", reason: "no video in result" };
      return { status: "SUCCESS", progress: "100%", url: absolute(ctx, url) };
    }
    return { status: "UNKNOWN", reason: "unrecognized status: " + trimmed(task.Status) };
  }
  const statuses = { queued: "QUEUED", processing: "IN_PROGRESS", running: "IN_PROGRESS", succeeded: "SUCCESS", failed: "FAILURE", canceled: "FAILURE", cancelled: "FAILURE", expired: "FAILURE" };
  const status = statuses[body.status];
  if (!status) return { status: "UNKNOWN", reason: "unrecognized status: " + trimmed(body.status) };
  if (status === "QUEUED") return { status: status, progress: "10%" };
  if (status === "IN_PROGRESS") return { status: status, progress: "50%" };
  if (status === "FAILURE") {
    const error = plainObject(body.error);
    return { status: status, progress: "100%", reason: trimmed(error && error.message) || body.status };
  }
  const url = artifactURLs(body).video;
  if (!url) return { status: "FAILURE", progress: "100%", reason: "no video in result" };
  return { status: status, progress: "100%", url: absolute(ctx, url) };
}

export function listArtifacts(task) {
  if (task.status !== "SUCCESS") return [];
  const urls = artifactURLs(task.data);
  const artifacts = [];
  if (urls.video) artifacts.push({ key: "video", type: "video", mimeType: "video/mp4" });
  if (urls.last_frame) artifacts.push({ key: "last_frame", type: "image" });
  return artifacts;
}

export function buildContentRequest(ctx) {
  const url = artifactURLs(ctx.data)[ctx.artifactKey];
  if (!url) throw new Error("artifact_not_found");
  if (relativePath(url)) return { url: baseOrigin(ctx.baseUrl) + url, method: ctx.clientRequest.method, headers: headers(ctx, false) };
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
}

// Super Vega reports the settled amounts; magi-2 bills the requested length.
export function extractUsageOnComplete(_task, _taskResult, body) {
  const task = vegaTask(body);
  if (!task) return null;
  const facts = {};
  const input = plainObject(task.Input) || {};
  const resolution = trimmed((plainObject(input.OutputConfig) || {}).Resolution);
  if (VEGA_RESOLUTIONS.includes(resolution)) facts.resolution = resolution;
  const usage = plainObject((plainObject(task.Output) || {}).Usage) || {};
  const output = Number(usage.OutputSeconds);
  if (Number.isFinite(output) && output > 0) facts.output_seconds = output;
  const inputSeconds = Number(usage.InputSeconds);
  if (Number.isFinite(inputSeconds) && inputSeconds >= 0 && usage.InputSeconds !== null && usage.InputSeconds !== undefined) facts.input_seconds = inputSeconds;
  const images = Number(usage.InputImageCount);
  if (Number.isInteger(images) && images >= 0 && usage.InputImageCount !== null && usage.InputImageCount !== undefined) facts.image_overage = Math.max(0, images - VEGA_FREE_IMAGES);
  return Object.keys(facts).length ? facts : null;
}
