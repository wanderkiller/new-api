package vertex

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	envconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/claude"
	"github.com/QuantumNous/new-api/relay/channel/gemini"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"

	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	RequestModeClaude     = 1
	RequestModeGemini     = 2
	RequestModeOpenSource = 3
)

var claudeModelMap = map[string]string{
	"claude-3-sonnet-20240229":   "claude-3-sonnet@20240229",
	"claude-3-opus-20240229":     "claude-3-opus@20240229",
	"claude-3-haiku-20240307":    "claude-3-haiku@20240307",
	"claude-3-5-sonnet-20240620": "claude-3-5-sonnet@20240620",
	"claude-3-5-sonnet-20241022": "claude-3-5-sonnet-v2@20241022",
	"claude-3-7-sonnet-20250219": "claude-3-7-sonnet@20250219",
	"claude-sonnet-4-20250514":   "claude-sonnet-4@20250514",
	"claude-opus-4-20250514":     "claude-opus-4@20250514",
	"claude-opus-4-1-20250805":   "claude-opus-4-1@20250805",
	"claude-sonnet-4-5-20250929": "claude-sonnet-4-5@20250929",
	"claude-haiku-4-5-20251001":  "claude-haiku-4-5@20251001",
	"claude-opus-4-5-20251101":   "claude-opus-4-5@20251101",
	"claude-opus-4-6":            "claude-opus-4-6",
	"claude-opus-4-7":            "claude-opus-4-7",
	"claude-opus-4-8":            "claude-opus-4-8",
}

const anthropicVersion = "vertex-2023-10-16"

type Adaptor struct {
	RequestMode        int
	AccountCredentials Credentials
}

func (a *Adaptor) ConvertGeminiRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeminiChatRequest) (any, error) {
	// Vertex AI's generateContent schema does not expose the Gemini API's
	// function-call identity fields. Strip both sides at this provider boundary.
	if model_setting.GetGeminiSettings().RemoveFunctionResponseIdEnabled {
		removeFunctionCallIDs(request)
	}
	geminiAdaptor := gemini.Adaptor{}
	return geminiAdaptor.ConvertGeminiRequest(c, info, request)
}

func removeFunctionCallIDs(request *dto.GeminiChatRequest) {
	if request == nil {
		return
	}

	if len(request.Contents) > 0 {
		for i := range request.Contents {
			if len(request.Contents[i].Parts) == 0 {
				continue
			}
			for j := range request.Contents[i].Parts {
				part := &request.Contents[i].Parts[j]
				if part.FunctionCall != nil {
					part.FunctionCall.ID = ""
				}
				if part.FunctionResponse != nil && len(part.FunctionResponse.ID) > 0 {
					part.FunctionResponse.ID = nil
				}
			}
		}
	}

	if len(request.Requests) > 0 {
		for i := range request.Requests {
			removeFunctionCallIDs(&request.Requests[i])
		}
	}
}

func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	switch a.RequestMode {
	case RequestModeGemini:
		geminiAdaptor := gemini.Adaptor{}
		converted, err := geminiAdaptor.ConvertClaudeRequest(c, info, request)
		if err != nil {
			return nil, err
		}
		if geminiRequest, ok := converted.(*dto.GeminiChatRequest); ok && model_setting.GetGeminiSettings().RemoveFunctionResponseIdEnabled {
			removeFunctionCallIDs(geminiRequest)
		}
		c.Set("request_model", request.Model)
		return converted, nil
	case RequestModeOpenSource:
		result, err := service.ConvertRequest(c, info, types.RelayFormatOpenAI, request)
		if err != nil {
			return nil, err
		}
		openaiRequest, ok := result.Value.(*dto.GeneralOpenAIRequest)
		if !ok {
			return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
		}
		return a.ConvertOpenAIRequest(c, info, openaiRequest)
	}
	claudeAdaptor := claude.Adaptor{}
	if _, err := claudeAdaptor.ConvertClaudeRequest(c, info, request); err != nil {
		return nil, err
	}
	if v, ok := claudeModelMap[info.UpstreamModelName]; ok {
		c.Set("request_model", v)
	} else {
		c.Set("request_model", request.Model)
	}
	vertexClaudeReq := copyRequest(request, anthropicVersion)
	return vertexClaudeReq, nil
}

func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	geminiAdaptor := gemini.Adaptor{}
	return geminiAdaptor.ConvertImageRequest(c, info, request)
}

// OutboundImageCount reads the image count of the Imagen body
// ConvertImageRequest builds.
func (a *Adaptor) OutboundImageCount(body []byte) (*uint, error) {
	geminiAdaptor := gemini.Adaptor{}
	return geminiAdaptor.OutboundImageCount(body)
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	if strings.HasPrefix(info.UpstreamModelName, "claude") {
		a.RequestMode = RequestModeClaude
	} else if strings.Contains(info.UpstreamModelName, "llama") ||
		// open source models
		strings.Contains(info.UpstreamModelName, "-maas") {
		a.RequestMode = RequestModeOpenSource
	} else if usesVertexGeminiOpenAICompat(info) {
		a.RequestMode = RequestModeOpenSource
	} else {
		a.RequestMode = RequestModeGemini
	}
}

// usesVertexGeminiOpenAICompat reports whether a Gemini request goes to
// Vertex's OpenAI-compatible endpoint. That endpoint serves Chat Completions
// only, so only Chat Completions and Claude Messages requests (converted to
// chat) use it; Responses and native Gemini requests stay native. API key
// credentials have no OpenAI-compatible URL and stay native too.
func usesVertexGeminiOpenAICompat(info *relaycommon.RelayInfo) bool {
	if !info.ChannelOtherSettings.VertexGeminiOpenAICompatEnabled ||
		info.ChannelOtherSettings.VertexKeyType == dto.VertexKeyTypeAPIKey {
		return false
	}
	if info.RelayFormat != types.RelayFormatOpenAI && info.RelayFormat != types.RelayFormatClaude {
		return false
	}
	return isVertexGeminiOpenAICompatibleModel(info)
}

func isVertexGeminiModel(modelName string) bool {
	modelName = strings.TrimPrefix(strings.ToLower(modelName), "google/")
	return strings.HasPrefix(modelName, "gemini")
}

// isVertexGeminiOpenAICompatibleModel reports whether this Gemini request
// should be rerouted through Vertex's OpenAI-compatible endpoint. Models
// carrying a thinking/effort model-name modifier are excluded. As of the
// rc.31 relay-conversion refactor, ApplyReasoningModelSuffix (relay entry
// layer, runs before Adaptor.Init) already strips that modifier out of
// UpstreamModelName and records it on info.ReasoningConversion instead — so
// the modifier can no longer be detected by re-parsing the (now-clean) model
// name here; check the carried state instead.
func isVertexGeminiOpenAICompatibleModel(info *relaycommon.RelayInfo) bool {
	return isVertexGeminiModel(info.UpstreamModelName) && info.ReasoningState() == nil
}

// thoughtSignatureBypassValue is Google's documented placeholder for a function
// call whose thought signature is unavailable; the native Gemini conversion
// attaches the same value (relaykit shared/gemini ThoughtSignatureBypassValue).
const thoughtSignatureBypassValue = "context_engineering_is_the_way_to_go"

// attachThoughtSignatureBypass gives each replayed assistant tool-call step a
// thought signature on Vertex's OpenAI-compatible endpoint, which rejects a
// step without one ("Function call is missing a thought_signature"). Steps
// produced by another channel of the same model carry no signature Vertex can
// use, so a conversation that fails over to this channel would otherwise fail.
// As in the native conversion, only the first call of a step needs it, and a
// step that already carries a signature is left untouched.
func attachThoughtSignatureBypass(request *dto.GeneralOpenAIRequest) {
	for i := range request.Messages {
		message := &request.Messages[i]
		if message.Role != "assistant" || len(message.ToolCalls) == 0 {
			continue
		}
		var toolCalls []map[string]any
		if common.Unmarshal(message.ToolCalls, &toolCalls) != nil || len(toolCalls) == 0 {
			continue
		}
		signed := slices.ContainsFunc(toolCalls, func(toolCall map[string]any) bool {
			extra, _ := toolCall["extra_content"].(map[string]any)
			google, _ := extra["google"].(map[string]any)
			signature, _ := google["thought_signature"].(string)
			return signature != ""
		})
		if signed {
			continue
		}
		extra, _ := toolCalls[0]["extra_content"].(map[string]any)
		if extra == nil {
			extra = map[string]any{}
			toolCalls[0]["extra_content"] = extra
		}
		google, _ := extra["google"].(map[string]any)
		if google == nil {
			google = map[string]any{}
			extra["google"] = google
		}
		google["thought_signature"] = thoughtSignatureBypassValue
		if raw, err := common.Marshal(toolCalls); err == nil {
			message.ToolCalls = raw
		}
	}
}

func (a *Adaptor) getRequestUrl(info *relaycommon.RelayInfo, modelName, suffix string) (string, error) {
	region := GetModelRegion(info.ApiVersion, info.OriginModelName)
	googleAPIVersion := DefaultAPIVersion
	if info.ChannelOtherSettings.VertexAPIVersion != "" {
		googleAPIVersion = info.ChannelOtherSettings.VertexAPIVersion
	}
	if info.ChannelOtherSettings.VertexKeyType != dto.VertexKeyTypeAPIKey {
		adc := &Credentials{}
		if err := common.Unmarshal([]byte(info.ApiKey), adc); err != nil {
			return "", fmt.Errorf("failed to decode credentials file: %w", err)
		}
		a.AccountCredentials = *adc

		if a.RequestMode == RequestModeGemini {
			return BuildGoogleModelURL(info.ChannelBaseUrl, googleAPIVersion, adc.ProjectID, region, modelName, suffix), nil
		} else if a.RequestMode == RequestModeClaude {
			return BuildAnthropicModelURL(info.ChannelBaseUrl, DefaultAPIVersion, adc.ProjectID, region, modelName, suffix), nil
		} else if a.RequestMode == RequestModeOpenSource {
			return BuildOpenSourceChatCompletionsURL(info.ChannelBaseUrl, adc.ProjectID, region), nil
		}
	} else {
		var keyPrefix string
		if strings.HasSuffix(suffix, "?alt=sse") {
			keyPrefix = "&"
		} else {
			keyPrefix = "?"
		}
		// An API key carries no project. Without a configured project ID the URL
		// keeps the express-mode form, which has no region in its path.
		projectID := strings.TrimSpace(info.ChannelOtherSettings.VertexProjectID)
		if a.RequestMode == RequestModeGemini {
			return fmt.Sprintf(
				"%s%skey=%s",
				BuildGoogleModelURL(info.ChannelBaseUrl, googleAPIVersion, projectID, region, modelName, suffix),
				keyPrefix,
				info.ApiKey,
			), nil
		} else if a.RequestMode == RequestModeClaude {
			return fmt.Sprintf(
				"%s%skey=%s",
				BuildAnthropicModelURL(info.ChannelBaseUrl, DefaultAPIVersion, projectID, region, modelName, suffix),
				keyPrefix,
				info.ApiKey,
			), nil
		}
	}
	return "", errors.New("unsupported request mode")
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	suffix := ""
	if a.RequestMode == RequestModeGemini {
		if info.IsStream {
			suffix = "streamGenerateContent?alt=sse"
		} else {
			suffix = "generateContent"
		}

		if strings.HasPrefix(info.UpstreamModelName, "imagen") {
			suffix = "predict"
		}
		return a.getRequestUrl(info, info.UpstreamModelName, suffix)
	} else if a.RequestMode == RequestModeClaude {
		if info.IsStream {
			suffix = "streamRawPredict?alt=sse"
		} else {
			suffix = "rawPredict"
		}
		model := info.UpstreamModelName
		if v, ok := claudeModelMap[info.UpstreamModelName]; ok {
			model = v
		}
		return a.getRequestUrl(info, model, suffix)
	} else if a.RequestMode == RequestModeOpenSource {
		return a.getRequestUrl(info, "", "")
	}
	return "", errors.New("unsupported request mode")
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	if info.ChannelOtherSettings.VertexKeyType != dto.VertexKeyTypeAPIKey {
		accessToken, err := getAccessToken(a, info)
		if err != nil {
			return err
		}
		req.Set("Authorization", "Bearer "+accessToken)
	}
	if a.AccountCredentials.ProjectID != "" {
		req.Set("x-goog-user-project", a.AccountCredentials.ProjectID)
	}
	if strings.Contains(info.UpstreamModelName, "claude") {
		claude.CommonClaudeHeadersOperation(c, req, info)
	}
	return nil
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	if request == nil {
		return nil, errors.New("request is nil")
	}
	if a.RequestMode == RequestModeGemini && strings.HasPrefix(info.UpstreamModelName, "imagen") {
		prompt := ""
		for _, m := range request.Messages {
			if m.Role == "user" {
				prompt = m.StringContent()
				if prompt != "" {
					break
				}
			}
		}
		if prompt == "" {
			if p, ok := request.Prompt.(string); ok {
				prompt = p
			}
		}
		if prompt == "" {
			return nil, errors.New("prompt is required for image generation")
		}

		imgReq := dto.ImageRequest{
			Model:  request.Model,
			Prompt: prompt,
			N:      lo.ToPtr(uint(1)),
			Size:   "1024x1024",
		}
		if request.N != nil && *request.N > 0 {
			imgReq.N = lo.ToPtr(uint(*request.N))
		}
		if request.Size != "" {
			imgReq.Size = request.Size
		}
		if len(request.ExtraBody) > 0 {
			var extra map[string]any
			if err := common.Unmarshal(request.ExtraBody, &extra); err == nil {
				if n, ok := extra["n"].(float64); ok && n > 0 {
					imgReq.N = lo.ToPtr(uint(n))
				}
				if size, ok := extra["size"].(string); ok {
					imgReq.Size = size
				}
				// accept aspectRatio in extra body (top-level or under parameters)
				if ar, ok := extra["aspectRatio"].(string); ok && ar != "" {
					imgReq.Size = ar
				}
				if params, ok := extra["parameters"].(map[string]any); ok {
					if ar, ok := params["aspectRatio"].(string); ok && ar != "" {
						imgReq.Size = ar
					}
				}
			}
		}
		c.Set("request_model", request.Model)
		return a.ConvertImageRequest(c, info, imgReq)
	}
	if a.RequestMode == RequestModeClaude {
		result, err := service.ConvertRequest(c, info, types.RelayFormatClaude, request)
		if err != nil {
			return nil, err
		}
		claudeReq, ok := result.Value.(*dto.ClaudeRequest)
		if !ok {
			return nil, fmt.Errorf("expected Anthropic Messages request, got %T", result.Value)
		}
		vertexClaudeReq := copyRequest(claudeReq, anthropicVersion)
		c.Set("request_model", claudeReq.Model)
		info.UpstreamModelName = claudeReq.Model
		return vertexClaudeReq, nil
	} else if a.RequestMode == RequestModeGemini {
		result, err := service.ConvertRequest(c, info, types.RelayFormatGemini, request)
		if err != nil {
			return nil, err
		}
		geminiRequest, ok := result.Value.(*dto.GeminiChatRequest)
		if !ok {
			return nil, fmt.Errorf("expected Gemini generateContent request, got %T", result.Value)
		}
		if model_setting.GetGeminiSettings().RemoveFunctionResponseIdEnabled {
			removeFunctionCallIDs(geminiRequest)
		}
		c.Set("request_model", request.Model)
		return geminiRequest, nil
	} else if a.RequestMode == RequestModeOpenSource {
		if info.ChannelOtherSettings.VertexGeminiOpenAICompatEnabled &&
			isVertexGeminiOpenAICompatibleModel(info) {
			upstreamModel := strings.TrimPrefix(info.UpstreamModelName, "google/")
			request.Model = "google/" + upstreamModel
			// Vertex forwards reasoning_effort to thinkingLevel verbatim and
			// rejects levels the model lacks (Gemini 4: minimal; Argon/Carbon:
			// xhigh). Apply the native path's per-model level table; budget
			// models and unknown models keep the client's value.
			if effort, err := reasoning.ParseEffort(request.ReasoningEffort); err == nil && effort != "" {
				render, err := reasoning.RenderGemini(strings.ToLower(upstreamModel), reasoning.Intent{Effort: effort}, nil, 0)
				if err == nil && render.Config != nil && render.Config.ThinkingLevel != "" {
					request.ReasoningEffort = strings.ToLower(render.Config.ThinkingLevel)
				}
			}
			if model_setting.GetGeminiSettings().FunctionCallThoughtSignatureEnabled {
				attachThoughtSignatureBypass(request)
			}
		}
		return request, nil
	}
	return nil, errors.New("unsupported request mode")
}

func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, nil
}

func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	//TODO implement me
	return nil, errors.New("not implemented")
}

func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	// Only a client Responses request is answered by the Gemini Responses
	// handlers; a chat request routed to Responses expects an OpenAI
	// Responses upstream, which Vertex does not have.
	if info.RelayFormat != types.RelayFormatOpenAIResponses ||
		a.RequestMode != RequestModeGemini || !isVertexGeminiModel(info.UpstreamModelName) {
		return nil, errors.New("not implemented")
	}
	geminiAdaptor := gemini.Adaptor{}
	converted, err := geminiAdaptor.ConvertOpenAIResponsesRequest(c, info, request)
	if err != nil {
		return nil, err
	}
	if geminiRequest, ok := converted.(*dto.GeminiChatRequest); ok && model_setting.GetGeminiSettings().RemoveFunctionResponseIdEnabled {
		removeFunctionCallIDs(geminiRequest)
	}
	c.Set("request_model", request.Model)
	return converted, nil
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	return channel.DoApiRequest(a, c, info, requestBody)
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	if info.RelayFormat == types.RelayFormatOpenAIResponses && a.RequestMode == RequestModeGemini {
		if info.IsStream {
			return gemini.GeminiResponsesStreamHandler(c, info, resp)
		}
		return gemini.GeminiResponsesHandler(c, info, resp)
	}
	if a.RequestMode == RequestModeOpenSource && isVertexGeminiModel(info.UpstreamModelName) {
		if newAPIError := countReasoningInCompletionTokens(resp, info.IsStream); newAPIError != nil {
			return nil, newAPIError
		}
	}
	claudeAdaptor := claude.Adaptor{}
	if info.IsStream {
		switch a.RequestMode {
		case RequestModeClaude:
			return claudeAdaptor.DoResponse(c, resp, info)
		case RequestModeGemini:
			if info.RelayMode == constant.RelayModeGemini {
				return gemini.GeminiTextGenerationStreamHandler(c, info, resp)
			} else {
				return gemini.GeminiChatStreamHandler(c, info, resp)
			}
		case RequestModeOpenSource:
			return openai.OaiStreamHandler(c, info, resp)
		}
	} else {
		switch a.RequestMode {
		case RequestModeClaude:
			return claudeAdaptor.DoResponse(c, resp, info)
		case RequestModeGemini:
			if info.RelayMode == constant.RelayModeGemini {
				return gemini.GeminiTextGenerationHandler(c, info, resp)
			} else {
				if strings.HasPrefix(info.UpstreamModelName, "imagen") {
					return gemini.GeminiImageHandler(c, info, resp)
				}
				return gemini.GeminiChatHandler(c, info, resp)
			}
		case RequestModeOpenSource:
			return openai.OpenaiHandler(c, info, resp)
		}
	}
	return
}

func (a *Adaptor) GetModelList() []string {
	var modelList []string
	for i, s := range ModelList {
		modelList = append(modelList, s)
		ModelList[i] = s
	}
	for i, s := range claude.ModelList {
		modelList = append(modelList, s)
		claude.ModelList[i] = s
	}
	for i, s := range gemini.ModelList {
		modelList = append(modelList, s)
		gemini.ModelList[i] = s
	}
	return modelList
}

func (a *Adaptor) GetChannelName() string {
	return ChannelName
}

// countReasoningInCompletionTokens rewrites the usage of Vertex's
// OpenAI-compatible Gemini endpoint to OpenAI semantics before the response
// is relayed and billed. That endpoint reports thinking tokens outside
// completion_tokens (prompt + completion + reasoning = total), while OpenAI
// and the native Gemini conversion count them inside completion_tokens; left
// as is, thinking tokens would be neither billed nor shown as output.
func countReasoningInCompletionTokens(resp *http.Response, stream bool) *types.NewAPIError {
	if resp == nil || resp.Body == nil {
		return nil
	}
	if stream {
		maxLine := helper.DefaultMaxScannerBufferSize
		if envconstant.StreamScannerMaxBufferMB > 0 {
			maxLine = envconstant.StreamScannerMaxBufferMB << 20
		}
		resp.Body = newReasoningUsageStream(resp.Body, maxLine)
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	body = reasoningInCompletionUsage(body)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return nil
}

// reasoningInCompletionUsage adds reasoning_tokens to completion_tokens when
// the reported total shows they were counted separately. A usage object that
// already counts them (prompt + completion = total) is left unchanged.
func reasoningInCompletionUsage(payload []byte) []byte {
	if !bytes.Contains(payload, []byte(`"reasoning_tokens"`)) {
		return payload
	}
	usage := gjson.GetBytes(payload, "usage")
	if !usage.IsObject() {
		return payload
	}
	prompt := usage.Get("prompt_tokens").Int()
	completion := usage.Get("completion_tokens").Int()
	reasoning := usage.Get("completion_tokens_details.reasoning_tokens").Int()
	total := usage.Get("total_tokens").Int()
	// Bounding every count by int32 keeps the sums below exact.
	for _, count := range []int64{prompt, completion, reasoning, total} {
		if count < 0 || count > math.MaxInt32 {
			return payload
		}
	}
	if reasoning == 0 || prompt+completion+reasoning > total {
		return payload
	}
	updated, err := sjson.SetBytes(payload, "usage.completion_tokens", completion+reasoning)
	if err != nil {
		return payload
	}
	return updated
}

type reasoningUsageStream struct {
	*io.PipeReader
	upstream io.Closer
}

// Close also closes the upstream body, which ends a copy blocked on a read.
func (s reasoningUsageStream) Close() error {
	_ = s.PipeReader.Close()
	return s.upstream.Close()
}

// newReasoningUsageStream applies reasoningInCompletionUsage to every SSE
// data line and passes all other bytes through unchanged. A line longer than
// maxLine fails the stream, as the relay stream scanner does.
func newReasoningUsageStream(upstream io.ReadCloser, maxLine int) io.ReadCloser {
	reader, writer := io.Pipe()
	go func() {
		defer upstream.Close()
		lines := bufio.NewScanner(upstream)
		lines.Buffer(make([]byte, 0, min(64<<10, maxLine)), maxLine)
		lines.Split(func(data []byte, atEOF bool) (int, []byte, error) {
			if i := bytes.IndexByte(data, '\n'); i >= 0 {
				return i + 1, data[:i+1], nil
			}
			if atEOF && len(data) > 0 {
				return len(data), data, nil
			}
			return 0, nil, nil
		})
		for lines.Scan() {
			if _, err := writer.Write(reasoningUsageSSELine(lines.Bytes())); err != nil {
				return
			}
		}
		_ = writer.CloseWithError(lines.Err())
	}()
	return reasoningUsageStream{PipeReader: reader, upstream: upstream}
}

func reasoningUsageSSELine(line []byte) []byte {
	content := bytes.TrimRight(line, "\r\n")
	payload, ok := bytes.CutPrefix(content, []byte("data:"))
	if !ok {
		return line
	}
	payload = bytes.TrimSpace(payload)
	updated := reasoningInCompletionUsage(payload)
	if bytes.Equal(updated, payload) {
		return line
	}
	rewritten := make([]byte, 0, len(updated)+len(line)-len(content)+6)
	rewritten = append(rewritten, "data: "...)
	rewritten = append(rewritten, updated...)
	return append(rewritten, line[len(content):]...)
}
