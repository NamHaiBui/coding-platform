package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/nambui/coding-platform/internal/types"
)

// OpenAICompatibleProvider implements LLMProvider for OpenAI-compatible endpoints

type OpenAICompatibleProvider struct {
	endpoint   string
	apiKey     string
	model      string
	maxTokens  int
	httpClient *http.Client
}

func NewOpenAICompatibleProvider(endpoint, apiKey, model string, maxTokens int) *OpenAICompatibleProvider {
	return &OpenAICompatibleProvider{
		endpoint:  endpoint,
		apiKey:    apiKey,
		model:     model,
		maxTokens: maxTokens,
		httpClient: &http.Client{
			Timeout: 5 * time.Minute,
		},
	}
}

func (p *OpenAICompatibleProvider) Chat(ctx context.Context, messages []types.Message, tools []types.ToolDefinition, model string, options map[string]interface{}) (*types.LLMResponse, error) {
	if model == "" {
		model = p.model
	}

	// Build request body
	reqBody := map[string]interface{}{
		"model":    model,
		"messages": p.convertMessages(messages),
	}

	// Add tools if provided
	if len(tools) > 0 {
		reqBody["tools"] = tools
		reqBody["tool_choice"] = "auto"
	}

	// Add options
	if p.maxTokens > 0 {
		reqBody["max_tokens"] = p.maxTokens
	}
	for k, v := range options {
		reqBody[k] = v
	}
	// Marshal request
	jsonData, err := json.Marshal(reqBody)
	log.Printf(string(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Create HTTP request
	req, err := http.NewRequestWithContext(ctx, "POST", p.endpoint+"/chat/completions", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	// TODO: Update for security reasons
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer " + p.apiKey)
	}

	// Send request
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse response
	var apiResp struct {
		Choices []struct {
			Message struct {
				Role      string `json:"role"`
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Type     string `json:"type"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls,omitempty"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
			TotalTokens      int `json:"total_tokens"`
		} `json:"usage"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no choices in response")
	}

	choice := apiResp.Choices[0]
	result := &types.LLMResponse{
		Content:      choice.Message.Content,
		FinishReason: choice.FinishReason,
		Usage: &types.UsageInfo{
			PromptTokens:     apiResp.Usage.PromptTokens,
			CompletionTokens: apiResp.Usage.CompletionTokens,
			TotalTokens:      apiResp.Usage.TotalTokens,
		},
	}

	// Parse tool calls
	if len(choice.Message.ToolCalls) > 0 {
		result.ToolCalls = make([]types.ToolCall, len(choice.Message.ToolCalls))
		for i, tc := range choice.Message.ToolCalls {
			var args map[string]interface{}
			json.Unmarshal([]byte(tc.Function.Arguments), &args)

			result.ToolCalls[i] = types.ToolCall{
				ID:        tc.ID,
				Type:      tc.Type,
				Name:      tc.Function.Name,
				Arguments: args,
			}
		}
	}

	return result, nil
}

// ChatStream sends a streaming chat request and returns a channel of deltas.
func (p *OpenAICompatibleProvider) ChatStream(ctx context.Context, messages []types.Message, tools []types.ToolDefinition, model string, options map[string]interface{}) (<-chan types.StreamDelta, error) {
	if model == "" {
		model = p.model
	}

	reqBody := map[string]interface{}{
		"model":    model,
		"messages": p.convertMessages(messages),
		"stream":   true,
	}

	if len(tools) > 0 {
		reqBody["tools"] = tools
		reqBody["tool_choice"] = "auto"
	}

	if p.maxTokens > 0 {
		reqBody["max_tokens"] = p.maxTokens
	}
	for k, v := range options {
		reqBody[k] = v
	}

	// Always request usage in streaming mode
	reqBody["stream_options"] = map[string]interface{}{
		"include_usage": true,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Use a client without global timeout for streaming (context handles cancellation)
	streamClient := &http.Client{}
	req, err := http.NewRequestWithContext(ctx, "POST", p.endpoint+"/chat/completions", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if p.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+p.apiKey)
	}

	resp, err := streamClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	ch := make(chan types.StreamDelta, 64)

	go func() {
		defer resp.Body.Close()
		defer close(ch)

		// Accumulators for tool calls being assembled across chunks
		toolCallAccum := make(map[int]*types.ToolCall) // index → accumulated tool call
		var finalUsage *types.UsageInfo

		scanner := bufio.NewScanner(resp.Body)
		// Increase buffer for large streaming responses
		scanner.Buffer(make([]byte, 0, 256*1024), 256*1024)

		for scanner.Scan() {
			line := scanner.Text()

			// Skip empty lines and comments
			if line == "" || strings.HasPrefix(line, ":") {
				continue
			}

			// SSE format: "data: {...}" or "data: [DONE]"
			if !strings.HasPrefix(line, "data: ") {
				continue
			}

			data := strings.TrimPrefix(line, "data: ")
			if data == "[DONE]" {
				break
			}

			var chunk struct {
				Choices []struct {
					Delta struct {
						Content   string `json:"content"`
						ToolCalls []struct {
							Index    int    `json:"index"`
							ID       string `json:"id"`
							Type     string `json:"type"`
							Function struct {
								Name      string `json:"name"`
								Arguments string `json:"arguments"`
							} `json:"function"`
						} `json:"tool_calls,omitempty"`
					} `json:"delta"`
					FinishReason *string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					PromptTokens     int `json:"prompt_tokens"`
					CompletionTokens int `json:"completion_tokens"`
					TotalTokens      int `json:"total_tokens"`
				} `json:"usage"`
			}

			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				continue // Skip malformed chunks
			}

			// Capture usage if present (usually in the final chunk)
			if chunk.Usage != nil {
				finalUsage = &types.UsageInfo{
					PromptTokens:     chunk.Usage.PromptTokens,
					CompletionTokens: chunk.Usage.CompletionTokens,
					TotalTokens:      chunk.Usage.TotalTokens,
				}
			}

			if len(chunk.Choices) == 0 {
				continue
			}

			choice := chunk.Choices[0]

			// Emit text delta
			if choice.Delta.Content != "" {
				select {
				case ch <- types.StreamDelta{Content: choice.Delta.Content}:
				case <-ctx.Done():
					return
				}
			}

			// Accumulate tool call deltas
			for _, tcDelta := range choice.Delta.ToolCalls {
				idx := tcDelta.Index
				if _, exists := toolCallAccum[idx]; !exists {
					toolCallAccum[idx] = &types.ToolCall{
						ID:   tcDelta.ID,
						Type: tcDelta.Type,
						Name: tcDelta.Function.Name,
					}
				} else {
					// Append to existing: accumulate arguments string
					if tcDelta.ID != "" {
						toolCallAccum[idx].ID = tcDelta.ID
					}
					if tcDelta.Function.Name != "" {
						toolCallAccum[idx].Name += tcDelta.Function.Name
					}
				}
				// Arguments are streamed as string fragments
				if tcDelta.Function.Arguments != "" {
					if toolCallAccum[idx].Arguments == nil {
						toolCallAccum[idx].Arguments = map[string]interface{}{
							"_raw": tcDelta.Function.Arguments,
						}
					} else {
						existing := toolCallAccum[idx].Arguments["_raw"]
						toolCallAccum[idx].Arguments["_raw"] = fmt.Sprintf("%v%s", existing, tcDelta.Function.Arguments)
					}
				}
			}
		}

		// Finalize tool calls: parse accumulated argument strings
		var finalToolCalls []types.ToolCall
		for i := 0; i < len(toolCallAccum); i++ {
			tc := toolCallAccum[i]
			if tc == nil {
				continue
			}
			// Parse the accumulated raw JSON arguments
			if rawArgs, ok := tc.Arguments["_raw"]; ok {
				rawStr := fmt.Sprintf("%v", rawArgs)
				var parsed map[string]interface{}
				if err := json.Unmarshal([]byte(rawStr), &parsed); err == nil {
					tc.Arguments = parsed
				} else {
					tc.Arguments = map[string]interface{}{"raw": rawStr}
				}
			}
			finalToolCalls = append(finalToolCalls, *tc)
		}

		// Emit final delta with tool calls and usage
		select {
		case ch <- types.StreamDelta{
			ToolCalls: finalToolCalls,
			Usage:     finalUsage,
			Done:      true,
		}:
		case <-ctx.Done():
		}
	}()

	return ch, nil
}

func (p *OpenAICompatibleProvider) GetDefaultModel() string {
	return p.model
}

func (p *OpenAICompatibleProvider) convertMessages(messages []types.Message) []map[string]interface{} {
	result := make([]map[string]interface{}, len(messages))
	for i, msg := range messages {
		m := map[string]interface{}{
			"role": msg.Role,
		}

		// Use content parts for multimodal messages
		if len(msg.ContentParts) > 0 {
			parts := make([]map[string]interface{}, len(msg.ContentParts))
			for j, part := range msg.ContentParts {
				p := map[string]interface{}{
					"type": part.Type,
				}
				switch part.Type {
				case "text":
					p["text"] = part.Text
				case "image_url":
					if part.ImageURL != nil {
						imgURL := map[string]interface{}{
							"url": part.ImageURL.URL,
						}
						if part.ImageURL.Detail != "" {
							imgURL["detail"] = part.ImageURL.Detail
						}
						p["image_url"] = imgURL
					}
				}
				parts[j] = p
			}
			m["content"] = parts
		} else {
			m["content"] = msg.Content
		}

		// Add tool calls if present
		if len(msg.ToolCalls) > 0 {
			toolCalls := make([]map[string]interface{}, len(msg.ToolCalls))
			for j, tc := range msg.ToolCalls {
				argsJSON, _ := json.Marshal(tc.Arguments)
				toolCalls[j] = map[string]interface{}{
					"id":   tc.ID,
					"type": tc.Type,
					"function": map[string]interface{}{
						"name":      tc.Name,
						"arguments": string(argsJSON),
					},
				}
			}
			m["tool_calls"] = toolCalls
		}

		// Add tool call ID for tool responses
		if msg.ToolCallID != "" {
			m["tool_call_id"] = msg.ToolCallID
		}

		result[i] = m
	}
	return result
}
