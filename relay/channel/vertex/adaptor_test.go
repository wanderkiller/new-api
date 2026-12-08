package vertex

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdaptorInitGeminiOpenAICompatibilityRouting(t *testing.T) {
	// Since the rc.31 relay-conversion refactor, thinking/effort model-name
	// modifiers are stripped by helper.ApplyReasoningModelSuffix (relay entry
	// layer) before Adaptor.Init ever runs: it normalizes UpstreamModelName to
	// the bare base and records the modifier on info.ReasoningConversion
	// instead. So a "thinking suffix" case is simulated with the base model
	// name plus a populated ReasoningConversion, not a suffixed model string.
	budget := 1024
	tests := []struct {
		name                string
		model               string
		enabled             bool
		reasoningConversion *dto.ReasoningConversionState
		relayFormat         types.RelayFormat
		keyType             dto.VertexKeyType
		requestMode         int
	}{
		{name: "Gemini defaults to native", model: "gemini-3.7-flash", requestMode: RequestModeGemini},
		{name: "Gemini opt-in uses OpenAI compatibility", model: "gemini-3.7-flash", enabled: true, requestMode: RequestModeOpenSource},
		{name: "Google-prefixed Gemini opt-in uses OpenAI compatibility", model: "google/gemini-3.7-flash", enabled: true, requestMode: RequestModeOpenSource},
		{name: "Gemini thinking modifier stays native", model: "gemini-3.7-flash", enabled: true, reasoningConversion: &dto.ReasoningConversionState{Mode: "enabled", BudgetTokens: &budget}, requestMode: RequestModeGemini},
		{name: "Gemini effort modifier stays native", model: "gemini-3.7-flash", enabled: true, reasoningConversion: &dto.ReasoningConversionState{Effort: "high"}, requestMode: RequestModeGemini},
		{name: "Imagen stays native", model: "imagen-4.0-generate-001", enabled: true, requestMode: RequestModeGemini},
		{name: "Claude remains Claude", model: "claude-sonnet-4", enabled: true, requestMode: RequestModeClaude},
		{name: "Llama remains OpenAI compatibility", model: "meta-llama-3-70b-instruct", enabled: true, requestMode: RequestModeOpenSource},
		{name: "MaaS remains OpenAI compatibility", model: "qwen2.5-72b-maas", enabled: true, requestMode: RequestModeOpenSource},
		{name: "Claude Messages client uses OpenAI compatibility", model: "gemini-3.7-flash", enabled: true, relayFormat: types.RelayFormatClaude, requestMode: RequestModeOpenSource},
		{name: "native Gemini client stays native", model: "gemini-3.7-flash", enabled: true, relayFormat: types.RelayFormatGemini, requestMode: RequestModeGemini},
		{name: "Responses client stays native", model: "gemini-3.7-flash", enabled: true, relayFormat: types.RelayFormatOpenAIResponses, requestMode: RequestModeGemini},
		{name: "embedding client stays native", model: "gemini-embedding-001", enabled: true, relayFormat: types.RelayFormatEmbedding, requestMode: RequestModeGemini},
		{name: "API key credentials stay native", model: "gemini-3.7-flash", enabled: true, keyType: dto.VertexKeyTypeAPIKey, requestMode: RequestModeGemini},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			relayFormat := tt.relayFormat
			if relayFormat == "" {
				relayFormat = types.RelayFormatOpenAI
			}
			adaptor := &Adaptor{}
			adaptor.Init(&relaycommon.RelayInfo{
				ReasoningConversion: tt.reasoningConversion,
				RelayFormat:         relayFormat,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: tt.model,
					ChannelOtherSettings: dto.ChannelOtherSettings{
						VertexGeminiOpenAICompatEnabled: tt.enabled,
						VertexKeyType:                   tt.keyType,
					},
				},
			})

			assert.Equal(t, tt.requestMode, adaptor.RequestMode)
		})
	}
}

func TestConvertOpenAIRequestGeminiOpenAICompatibilityPrefixesModel(t *testing.T) {
	tests := []struct {
		name          string
		upstreamModel string
		requestModel  string
		expectedModel string
	}{
		{name: "Gemini", upstreamModel: "gemini-3.7-flash", requestModel: "customer-gemini", expectedModel: "google/gemini-3.7-flash"},
		{name: "already prefixed Gemini", upstreamModel: "google/gemini-3.7-flash", requestModel: "customer-gemini", expectedModel: "google/gemini-3.7-flash"},
		{name: "Llama stays unchanged", upstreamModel: "meta-llama-3-70b-instruct", requestModel: "meta-llama-3-70b-instruct", expectedModel: "meta-llama-3-70b-instruct"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := &dto.GeneralOpenAIRequest{Model: tt.requestModel}
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: tt.upstreamModel,
				ChannelOtherSettings: dto.ChannelOtherSettings{
					VertexGeminiOpenAICompatEnabled: true,
				},
			}}
			adaptor := &Adaptor{}
			adaptor.Init(info)

			convertedValue, err := adaptor.ConvertOpenAIRequest(nil, info, request)
			require.NoError(t, err)
			converted, ok := convertedValue.(*dto.GeneralOpenAIRequest)
			require.True(t, ok)
			assert.Same(t, request, converted)
			assert.Equal(t, tt.expectedModel, converted.Model)
		})
	}
}

func TestConvertOpenAIRequestGeminiOpenAICompatibilityMapsReasoningEffort(t *testing.T) {
	tests := []struct {
		model    string
		effort   string
		expected string
	}{
		{model: "gemini-4-neon", effort: "minimal", expected: "low"},
		{model: "gemini-4-neon", effort: "xhigh", expected: "xhigh"},
		{model: "gemini-4-hydrogen", effort: "max", expected: "xhigh"},
		{model: "gemini-4-argon", effort: "xhigh", expected: "high"},
		{model: "gemini-4-carbon", effort: "none", expected: "low"},
		{model: "gemini-4-carbon", effort: "medium", expected: "medium"},
		{model: "gemini-3.7-flash", effort: "minimal", expected: "minimal"},
		{model: "gemini-2.5-flash", effort: "minimal", expected: "minimal"},
		{model: "gemini-4-neon", effort: "", expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.model+"/"+tt.effort, func(t *testing.T) {
			request := &dto.GeneralOpenAIRequest{Model: tt.model, ReasoningEffort: tt.effort}
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: tt.model,
				ChannelOtherSettings: dto.ChannelOtherSettings{
					VertexGeminiOpenAICompatEnabled: true,
				},
			}}
			adaptor := &Adaptor{}
			adaptor.Init(info)

			convertedValue, err := adaptor.ConvertOpenAIRequest(nil, info, request)
			require.NoError(t, err)
			converted, ok := convertedValue.(*dto.GeneralOpenAIRequest)
			require.True(t, ok)
			assert.Equal(t, tt.expected, converted.ReasoningEffort)
		})
	}
}

func TestGeminiOpenAICompatibilityPreservesThoughtSignatureResponse(t *testing.T) {
	const upstreamResponse = `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"google/gemini-3.7-flash","choices":[{"index":0,"message":{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_current_time","arguments":"{}"},"extra_content":{"google":{"thought_signature":"signature-value"}}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3.7-flash",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				VertexGeminiOpenAICompatEnabled: true,
			},
		},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)

	_, apiErr := adaptor.DoResponse(context, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(upstreamResponse)),
	}, info)
	require.Nil(t, apiErr)
	assert.Equal(t, upstreamResponse, recorder.Body.String())
}

func TestConvertOpenAIRequestGeminiOpenAICompatibilitySignsUnsignedToolCallSteps(t *testing.T) {
	signed := `[{"id":"call_a","type":"function","function":{"name":"lookup","arguments":"{}"},"extra_content":{"google":{"thought_signature":"real-signature"}}}]`
	unsigned := `[{"id":"call_b","type":"function","function":{"name":"lookup","arguments":"{}"}},{"id":"call_c","type":"function","function":{"name":"lookup","arguments":"{}"}}]`
	request := &dto.GeneralOpenAIRequest{
		Model: "gemini-flash",
		Messages: []dto.Message{
			{Role: "user", Content: "question"},
			{Role: "assistant", ToolCalls: []byte(signed)},
			{Role: "tool", ToolCallId: "call_a", Content: "{}"},
			{Role: "assistant", ToolCalls: []byte(unsigned)},
			{Role: "tool", ToolCallId: "call_b", Content: "{}"},
			{Role: "tool", ToolCallId: "call_c", Content: "{}"},
		},
	}
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, ChannelMeta: &relaycommon.ChannelMeta{
		UpstreamModelName: "gemini-3.8-flash",
		ChannelOtherSettings: dto.ChannelOtherSettings{
			VertexGeminiOpenAICompatEnabled: true,
		},
	}}
	adaptor := &Adaptor{}
	adaptor.Init(info)

	_, err := adaptor.ConvertOpenAIRequest(nil, info, request)
	require.NoError(t, err)

	assert.JSONEq(t, signed, string(request.Messages[1].ToolCalls))
	assert.JSONEq(t,
		`[{"id":"call_b","type":"function","function":{"name":"lookup","arguments":"{}"},"extra_content":{"google":{"thought_signature":"`+thoughtSignatureBypassValue+`"}}},{"id":"call_c","type":"function","function":{"name":"lookup","arguments":"{}"}}]`,
		string(request.Messages[3].ToolCalls))
}

func TestConvertClaudeRequestGeminiModelsUseTheUpstreamFormat(t *testing.T) {
	tests := []struct {
		name     string
		compat   bool
		expected []string
	}{
		{name: "OpenAI compatibility", compat: true, expected: []string{`"model":"google/gemini-3.8-flash"`, `"messages":`, `"type":"function"`, thoughtSignatureBypassValue}},
		{name: "native Gemini", expected: []string{`"contents":`, `"functionDeclarations":`, `"functionResponse":`}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{
				RelayFormat:     types.RelayFormatClaude,
				OriginModelName: "gemini-flash",
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeVertexAi,
					UpstreamModelName: "gemini-3.8-flash",
					ChannelOtherSettings: dto.ChannelOtherSettings{
						VertexGeminiOpenAICompatEnabled: tt.compat,
					},
				},
			}
			var request dto.ClaudeRequest
			require.NoError(t, common.UnmarshalJsonStr(`{"model":"gemini-3.8-flash","max_tokens":64,
				"tools":[{"name":"lookup","description":"Look up.","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}],
				"messages":[{"role":"user","content":"question"},
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"lookup","input":{"q":"x"}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"ok"}]}]}`, &request))
			adaptor := &Adaptor{}
			adaptor.Init(info)

			converted, err := adaptor.ConvertClaudeRequest(c, info, &request)
			require.NoError(t, err)
			body, err := common.Marshal(converted)
			require.NoError(t, err)

			for _, fragment := range tt.expected {
				assert.Contains(t, string(body), fragment)
			}
			assert.NotContains(t, string(body), "anthropic_version")
		})
	}
}

func TestReasoningInCompletionUsage(t *testing.T) {
	tests := []struct {
		name     string
		payload  string
		expected string
	}{
		{
			name:     "Vertex counts reasoning outside completion",
			payload:  `{"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`,
			expected: `{"usage":{"prompt_tokens":20,"completion_tokens":186,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`,
		},
		{
			name:     "tool-use prompt tokens in the total",
			payload:  `{"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":210,"completion_tokens_details":{"reasoning_tokens":183}}}`,
			expected: `{"usage":{"prompt_tokens":20,"completion_tokens":186,"total_tokens":210,"completion_tokens_details":{"reasoning_tokens":183}}}`,
		},
		{
			name:     "OpenAI semantics already include reasoning",
			payload:  `{"usage":{"prompt_tokens":20,"completion_tokens":186,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`,
			expected: `{"usage":{"prompt_tokens":20,"completion_tokens":186,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`,
		},
		{
			name:     "no reasoning",
			payload:  `{"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23,"completion_tokens_details":{"reasoning_tokens":0}}}`,
			expected: `{"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":23,"completion_tokens_details":{"reasoning_tokens":0}}}`,
		},
		{
			name:     "missing total",
			payload:  `{"usage":{"prompt_tokens":20,"completion_tokens":3,"completion_tokens_details":{"reasoning_tokens":183}}}`,
			expected: `{"usage":{"prompt_tokens":20,"completion_tokens":3,"completion_tokens_details":{"reasoning_tokens":183}}}`,
		},
		{
			name:     "counts whose sum would overflow",
			payload:  `{"usage":{"prompt_tokens":0,"completion_tokens":4611686018427387904,"total_tokens":10,"completion_tokens_details":{"reasoning_tokens":4611686018427387904}}}`,
			expected: `{"usage":{"prompt_tokens":0,"completion_tokens":4611686018427387904,"total_tokens":10,"completion_tokens_details":{"reasoning_tokens":4611686018427387904}}}`,
		},
		{
			name:     "negative completion",
			payload:  `{"usage":{"prompt_tokens":20,"completion_tokens":-100,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`,
			expected: `{"usage":{"prompt_tokens":20,"completion_tokens":-100,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`,
		},
		{
			name:     "no usage object",
			payload:  `{"choices":[{"delta":{"content":"reasoning_tokens"}}]}`,
			expected: `{"choices":[{"delta":{"content":"reasoning_tokens"}}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.JSONEq(t, tt.expected, string(reasoningInCompletionUsage([]byte(tt.payload))))
		})
	}
}

func TestReasoningUsageStreamRewritesOnlyUsageFrames(t *testing.T) {
	input := "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\r\n\r\n" +
		"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":18,\"total_tokens\":247,\"completion_tokens_details\":{\"reasoning_tokens\":218}}}\r\n\r\n" +
		"data: [DONE]\n"
	stream := newReasoningUsageStream(io.NopCloser(strings.NewReader(input)), 1<<20)
	output, err := io.ReadAll(stream)
	require.NoError(t, err)
	require.NoError(t, stream.Close())

	lines := strings.Split(string(output), "\r\n")
	require.Len(t, lines, 5)
	assert.Equal(t, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}", lines[0])
	assert.Equal(t, "", lines[1])
	usage, ok := strings.CutPrefix(lines[2], "data: ")
	require.True(t, ok)
	assert.JSONEq(t, `{"choices":[],"usage":{"prompt_tokens":11,"completion_tokens":236,"total_tokens":247,"completion_tokens_details":{"reasoning_tokens":218}}}`, usage)
	assert.Equal(t, "data: [DONE]\n", lines[4])
}

func TestDoResponseBillsGeminiReasoningTokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3.8-flash",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				VertexGeminiOpenAICompatEnabled: true,
			},
		},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)
	require.Equal(t, RequestModeOpenSource, adaptor.RequestMode)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"id":"r","object":"chat.completion","model":"google/gemini-3.8-flash",` +
			`"choices":[{"index":0,"message":{"role":"assistant","content":"391"},"finish_reason":"stop"}],` +
			`"usage":{"prompt_tokens":20,"completion_tokens":3,"total_tokens":206,"completion_tokens_details":{"reasoning_tokens":183}}}`)),
	}

	usage, newAPIError := adaptor.DoResponse(c, resp, info)
	require.Nil(t, newAPIError)

	billed, ok := usage.(*dto.Usage)
	require.True(t, ok)
	assert.Equal(t, 20, billed.PromptTokens)
	assert.Equal(t, 186, billed.CompletionTokens)
	assert.Equal(t, 206, billed.TotalTokens)
	assert.Contains(t, recorder.Body.String(), `"completion_tokens":186`)
}

func TestGeminiResponsesRequestsUseNativeGemini(t *testing.T) {
	tests := []struct {
		name    string
		model   string
		wantErr bool
	}{
		{name: "Gemini with OpenAI compatibility on", model: "gemini-3.8-flash"},
		{name: "Llama stays unsupported", model: "meta-llama-3-70b-instruct", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{
				RelayMode:       relayconstant.RelayModeResponses,
				RelayFormat:     types.RelayFormatOpenAIResponses,
				OriginModelName: "gemini-flash",
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeVertexAi,
					UpstreamModelName: tt.model,
					ChannelOtherSettings: dto.ChannelOtherSettings{
						VertexGeminiOpenAICompatEnabled: true,
					},
				},
			}
			var request dto.OpenAIResponsesRequest
			require.NoError(t, common.UnmarshalJsonStr(`{"model":"gemini-flash","input":"Write add(a,b).","max_output_tokens":64}`, &request))
			adaptor := &Adaptor{}
			adaptor.Init(info)

			converted, err := adaptor.ConvertOpenAIResponsesRequest(c, info, request)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, RequestModeGemini, adaptor.RequestMode)
			body, err := common.Marshal(converted)
			require.NoError(t, err)
			assert.Contains(t, string(body), `"contents":`)
			assert.Contains(t, string(body), "Write add(a,b).")
		})
	}
}

func TestReasoningUsageStreamFailsOnOverlongLine(t *testing.T) {
	input := "data: {\"choices\":[]}\n" + "data: " + strings.Repeat("x", 128) + "\n"
	stream := newReasoningUsageStream(io.NopCloser(strings.NewReader(input)), 64)
	output, err := io.ReadAll(stream)

	require.ErrorIs(t, err, bufio.ErrTooLong)
	assert.Equal(t, "data: {\"choices\":[]}\n", string(output))
}

func TestChatRoutedToResponsesStaysUnsupported(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeChatCompletions,
		RelayFormat: types.RelayFormatOpenAI,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeVertexAi,
			UpstreamModelName: "gemini-3.8-flash",
		},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)
	require.Equal(t, RequestModeGemini, adaptor.RequestMode)

	_, err := adaptor.ConvertOpenAIResponsesRequest(nil, info, dto.OpenAIResponsesRequest{Model: "gemini-flash"})
	require.Error(t, err)
}

func TestDoResponseClaudeStreamBillsReasoningAndStartsOnce(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, "vertex-claude-stream")
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		IsStream:    true,
		DisablePing: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeVertexAi,
			UpstreamModelName: "gemini-3.8-flash",
			ChannelOtherSettings: dto.ChannelOtherSettings{
				VertexGeminiOpenAICompatEnabled: true,
			},
		},
	}
	adaptor := &Adaptor{}
	adaptor.Init(info)
	require.Equal(t, RequestModeOpenSource, adaptor.RequestMode)
	body := strings.Join([]string{
		`data: {"id":"r","object":"chat.completion.chunk","model":"google/gemini-3.8-flash","choices":[{"index":0,"delta":{"role":"assistant","content":"def add(a, b): return a + b"}}]}`,
		``,
		`data: {"id":"r","object":"chat.completion.chunk","model":"google/gemini-3.8-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":18,"total_tokens":247,"completion_tokens_details":{"reasoning_tokens":218}}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	usage, newAPIError := adaptor.DoResponse(c, resp, info)
	require.Nil(t, newAPIError)

	billed, ok := usage.(*dto.Usage)
	require.True(t, ok)
	assert.Equal(t, 11, billed.PromptTokens)
	assert.Equal(t, 236, billed.CompletionTokens)
	got := recorder.Body.String()
	assert.Equal(t, 1, strings.Count(got, "event: message_start\n"))
	assert.Contains(t, got, `"output_tokens":236`)
	assert.Contains(t, got, "def add(a, b)")
}
