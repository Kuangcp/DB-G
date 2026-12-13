package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"

	openai "github.com/sashabaranov/go-openai"
)

// OpenAIConfig 是 OpenAI-compatible 服务的连接配置。
type OpenAIConfig struct {
	BaseURL string
	APIKey  string
}

// OpenAIProvider 用 OpenAI-compatible 协议访问聊天补全服务。
type OpenAIProvider struct {
	client  *openai.Client
	http    *http.Client
	baseURL string
	apiKey  string
}

// NewOpenAIProvider 创建 Provider；BaseURL 形如 http://127.0.0.1:11434/v1。
func NewOpenAIProvider(cfg OpenAIConfig) *OpenAIProvider {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cc := openai.DefaultConfig(cfg.APIKey)
	if base != "" {
		cc.BaseURL = base
	}
	// 流式请求不能用 Client.Timeout（会截断长回答），只限制建连/握手/响应头；
	// 流中长时间无事件由 ui 侧的空闲看门狗处理。
	httpClient := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ExpectContinueTimeout: time.Second,
	}}
	cc.HTTPClient = httpClient
	if base == "" {
		base = openai.DefaultConfig("").BaseURL
	}
	return &OpenAIProvider{
		client:  openai.NewClientWithConfig(cc),
		http:    httpClient,
		baseURL: base,
		apiKey:  strings.TrimSpace(cfg.APIKey),
	}
}

// Models 返回服务端可用模型；本地服务不支持时返回错误由 UI 展示。
func (p *OpenAIProvider) Models(ctx context.Context) ([]string, error) {
	resp, err := p.client.ListModels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(resp.Models))
	for _, m := range resp.Models {
		if m.ID != "" {
			out = append(out, m.ID)
		}
	}
	sort.Strings(out)
	return out, nil
}

// ErrEmptyReply 表示模型把输出额度全部花在推理上，没有留下可见回答。
var ErrEmptyReply = errors.New("model returned no answer (the output limit may have been spent on reasoning)")

// ErrEmptyStream 表示服务端在发出任何数据帧前就结束了响应。
var ErrEmptyStream = errors.New("stream ended before the model sent any data")

// Request 在协议层使用的请求体；只带本项目实际会用到的字段。
type chatRequest struct {
	Model           string            `json:"model"`
	Messages        []chatRequestMsg  `json:"messages"`
	Temperature     float32           `json:"temperature,omitempty"`
	MaxTokens       int               `json:"max_tokens,omitempty"`
	Stream          bool              `json:"stream"`
	ReasoningEffort string            `json:"reasoning_effort,omitempty"`
	Tools           []chatRequestTool `json:"tools,omitempty"`
	ToolChoice      string            `json:"tool_choice,omitempty"`
}

type chatRequestTool struct {
	Type     string              `json:"type"`
	Function chatRequestFunction `json:"function"`
}

type chatRequestFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type chatRequestToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatRequestMsg struct {
	Role       string                `json:"role"`
	Content    string                `json:"content"`
	ToolCalls  []chatRequestToolCall `json:"tool_calls,omitempty"`
	ToolCallID string                `json:"tool_call_id,omitempty"`
}

type wireUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type wireToolCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type wireChoice struct {
	Delta struct {
		Content   string         `json:"content"`
		ToolCalls []wireToolCall `json:"tool_calls"`
	} `json:"delta"`
	Message struct {
		Content   string         `json:"content"`
		ToolCalls []wireToolCall `json:"tool_calls"`
	} `json:"message"`
	FinishReason string `json:"finish_reason"`
}

type wireError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type wireEnvelope struct {
	Choices []wireChoice `json:"choices"`
	Usage   *wireUsage   `json:"usage"`
	Error   *wireError   `json:"error"`
}

// Stream 发起一次流式聊天补全；事件流在 ctx 结束时关闭。
func (p *OpenAIProvider) Stream(ctx context.Context, req Request) (<-chan Event, error) {
	body := chatRequest{
		Model:           req.Model,
		Temperature:     req.Temperature,
		MaxTokens:       req.MaxTokens,
		Stream:          true,
		ReasoningEffort: strings.TrimSpace(req.ReasoningEffort),
		ToolChoice:      strings.TrimSpace(req.ToolChoice),
	}
	for _, t := range req.Tools {
		body.Tools = append(body.Tools, chatRequestTool{
			Type:     "function",
			Function: chatRequestFunction(t),
		})
	}
	for _, m := range req.Messages {
		msg := chatRequestMsg{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
		for _, tc := range m.ToolCalls {
			call := chatRequestToolCall{ID: tc.ID, Type: "function"}
			call.Function.Name = tc.Name
			call.Function.Arguments = tc.Arguments
			msg.ToolCalls = append(msg.ToolCalls, call)
		}
		body.Messages = append(body.Messages, msg)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if p.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.apiKey)
	}
	resp, err := p.http.Do(httpReq)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		return nil, fmt.Errorf("chat completion: %s", apiErrorText(resp.StatusCode, payload))
	}
	ch := make(chan Event, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()
		emit := func(ev Event) bool {
			select {
			case ch <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}
		if !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
			emitNonStreaming(resp.Body, emit)
			return
		}
		readSSE(ctx, resp.Body, emit)
	}()
	return ch, nil
}

// emitNonStreaming 处理忽略 stream=true、直接返回普通 JSON 的兼容服务。
func emitNonStreaming(body io.Reader, emit func(Event) bool) {
	payload, err := io.ReadAll(io.LimitReader(body, 4<<20))
	if err != nil {
		emit(Event{Kind: EventError, Err: err})
		return
	}
	var env wireEnvelope
	if err := json.Unmarshal(payload, &env); err != nil {
		emit(Event{Kind: EventError, Err: fmt.Errorf("chat completion: %s", apiErrorText(0, payload))})
		return
	}
	if env.Error != nil {
		emit(Event{Kind: EventError, Err: errors.New(wireErrorMessage(env.Error, 0, nil))})
		return
	}
	if len(env.Choices) == 0 {
		emit(Event{Kind: EventError, Err: ErrEmptyReply})
		return
	}
	text := env.Choices[0].Message.Content
	if text == "" {
		text = env.Choices[0].Delta.Content
	}
	if text != "" && !emit(Event{Kind: EventText, Text: text}) {
		return
	}
	emitUsage(env.Usage, emit)
	toolCalls := env.Choices[0].Message.ToolCalls
	if len(toolCalls) == 0 {
		toolCalls = env.Choices[0].Delta.ToolCalls
	}
	gotTool := false
	for _, tc := range toolCalls {
		if tc.Function.Name == "" {
			continue
		}
		gotTool = true
		if !emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{
			ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments,
		}}) {
			return
		}
	}
	if text == "" && !gotTool {
		emit(Event{Kind: EventError, Err: ErrEmptyReply})
		return
	}
	emit(Event{Kind: EventDone})
}

// readSSE 逐事件读取 SSE。空 data 行与 `: keepalive` 注释是合法心跳，
// 必须跳过；把它们当 JSON 解析会得到 "unexpected end of JSON input"。
func readSSE(ctx context.Context, body io.Reader, emit func(Event) bool) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64<<10), 8<<20)
	frames := 0
	gotText := false
	gotTool := false
	finishReason := ""
	toolOrder := []int{}
	toolCalls := map[int]*wireToolCall{}
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if strings.HasPrefix(line, ":") {
			continue // SSE 注释/心跳
		}
		if !strings.HasPrefix(line, "data:") {
			continue // event:/id:/retry: 与本协议无关
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" {
			continue // 空心跳帧
		}
		if payload == "[DONE]" {
			emitToolCalls(toolCalls, toolOrder, emit)
			if !gotText && !gotTool && finishReason == "length" {
				emit(Event{Kind: EventError, Err: ErrEmptyReply})
			} else {
				emit(Event{Kind: EventDone})
			}
			return
		}
		var env wireEnvelope
		if err := json.Unmarshal([]byte(payload), &env); err != nil {
			emit(Event{Kind: EventError, Err: fmt.Errorf("decode stream: %w", err)})
			return
		}
		frames++
		if env.Error != nil {
			emit(Event{Kind: EventError, Err: errors.New(wireErrorMessage(env.Error, 0, nil))})
			return
		}
		for _, choice := range env.Choices {
			if choice.Delta.Content != "" {
				gotText = true
				if !emit(Event{Kind: EventText, Text: choice.Delta.Content}) {
					return
				}
			}
			for _, tc := range choice.Delta.ToolCalls {
				acc := toolCalls[tc.Index]
				if acc == nil {
					acc = &wireToolCall{Index: tc.Index}
					toolCalls[tc.Index] = acc
					toolOrder = append(toolOrder, tc.Index)
				}
				if tc.ID != "" {
					acc.ID = tc.ID
				}
				if tc.Type != "" {
					acc.Type = tc.Type
				}
				if tc.Function.Name != "" {
					acc.Function.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					acc.Function.Arguments += tc.Function.Arguments
				}
				gotTool = true
			}
			if choice.FinishReason != "" {
				finishReason = choice.FinishReason
			}
		}
		if env.Usage != nil {
			emitUsage(env.Usage, emit)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err := scanner.Err(); err != nil {
		emit(Event{Kind: EventError, Err: err})
		return
	}
	switch {
	case frames == 0:
		emit(Event{Kind: EventError, Err: ErrEmptyStream})
	case !gotText && !gotTool && finishReason == "length":
		emit(Event{Kind: EventError, Err: ErrEmptyReply})
	default:
		emitToolCalls(toolCalls, toolOrder, emit)
		emit(Event{Kind: EventDone})
	}
}

// emitToolCalls 在流结束时按 index 顺序发出完整工具调用。
func emitToolCalls(calls map[int]*wireToolCall, order []int, emit func(Event) bool) {
	sort.Ints(order)
	for _, index := range order {
		tc := calls[index]
		if tc == nil || tc.Function.Name == "" {
			continue
		}
		if !emit(Event{Kind: EventToolCall, ToolCall: &ToolCall{
			ID: tc.ID, Name: tc.Function.Name, Arguments: tc.Function.Arguments,
		}}) {
			return
		}
	}
}

func emitUsage(u *wireUsage, emit func(Event) bool) {
	if u == nil {
		return
	}
	emit(Event{Kind: EventUsage, Usage: &Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
	}})
}

// wireErrorMessage 提取服务端错误文案；没有 message 时退回状态文本。
func wireErrorMessage(e *wireError, status int, raw []byte) string {
	if msg := strings.TrimSpace(e.Message); msg != "" {
		return msg
	}
	if e.Type != "" {
		return e.Type
	}
	return apiErrorText(status, raw)
}

// apiErrorText 从错误响应体里取 message；解析不了就带上状态码与截断后的原文。
func apiErrorText(status int, raw []byte) string {
	var env wireEnvelope
	if json.Unmarshal(raw, &env) == nil && env.Error != nil {
		if msg := wireErrorMessage(env.Error, status, nil); strings.TrimSpace(msg) != "" {
			return msg
		}
	}
	text := strings.TrimSpace(string(raw))
	if text != "" {
		runes := []rune(text)
		if len(runes) > 300 {
			text = string(runes[:300]) + "…"
		}
		if status > 0 {
			return fmt.Sprintf("HTTP %d: %s", status, text)
		}
		return text
	}
	if status > 0 {
		if s := http.StatusText(status); s != "" {
			return fmt.Sprintf("HTTP %d %s", status, s)
		}
		return fmt.Sprintf("HTTP %d", status)
	}
	return "empty response"
}
