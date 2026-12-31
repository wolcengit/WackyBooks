package server

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type aiResponseEvent struct {
	Type     string
	Delta    string
	Text     string
	Response struct {
		Status string
		Usage  struct {
			Total int `json:"total_tokens"`
		}
		Incomplete struct {
			Reason string
		} `json:"incomplete_details"`
		Output []struct {
			Type    string
			Content []struct{ Type, Text string }
		}
	}
}

// SSE repeats the output in delta, done and completed events. Bound the wire
// data separately and only accept a complete response, even for valid JSON.
func readAIResponses(r io.Reader) (string, int, error) {
	const maxEvent = 4 * aiResponseLimit
	stream := &io.LimitedReader{R: r, N: 16 * aiResponseLimit}
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(nil, maxEvent)
	var data, content strings.Builder
	var name string
	var refused bool
	for scanner.Scan() {
		line := strings.TrimPrefix(scanner.Text(), "\ufeff")
		if line != "" {
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				name = value
			case "data":
				if data.Len()+len(value) >= maxEvent {
					return "", 0, fmt.Errorf("%w，流式事件过大", errAIResponse)
				}
				data.WriteString(value)
				data.WriteByte('\n')
			}
			continue
		}
		if data.Len() == 0 {
			name = ""
			continue
		}
		if strings.TrimSpace(data.String()) == "[DONE]" {
			break
		}
		event := aiResponseEvent{Type: name}
		if json.Unmarshal([]byte(data.String()), &event) != nil || event.Type == "" {
			return "", 0, errors.New("Responses 流式事件格式错误，请检查服务类型和基地址")
		}
		data.Reset()
		name = ""
		res := event.Response
		tokens := res.Usage.Total
		switch event.Type {
		case "response.output_text.delta":
			content.WriteString(event.Delta)
		case "response.output_text.done":
			if content.Len() == 0 {
				content.WriteString(event.Text)
			}
		case "response.refusal.delta", "response.refusal.done":
			refused = true
		case "error", "response.failed":
			return "", tokens, errors.New("Responses 服务生成失败，请检查服务状态及模型设置")
		case "response.incomplete":
			switch res.Incomplete.Reason {
			case "max_output_tokens":
				return "", tokens, fmt.Errorf("%w，生成长度达到上限，结果被截断", errAIResponse)
			case "content_filter":
				return "", tokens, errors.New("模型服务已过滤本次结果")
			}
			return "", tokens, fmt.Errorf("%w，模型未完成生成", errAIResponse)
		case "response.completed":
			if res.Status != "" && res.Status != "completed" {
				return "", tokens, errors.New("模型未正常结束生成，请检查服务状态及模型设置")
			}
			var final strings.Builder
			for _, item := range res.Output {
				if item.Type != "message" {
					continue
				}
				for _, part := range item.Content {
					switch part.Type {
					case "output_text":
						final.WriteString(part.Text)
					case "refusal":
						refused = true
					}
				}
			}
			if refused {
				return "", tokens, errors.New("模型拒绝了本次请求")
			}
			if final.Len() >= aiResponseLimit {
				return "", tokens, fmt.Errorf("%w，响应达到 1 MiB 限制", errAIResponse)
			}
			if final.Len() > 0 {
				return final.String(), tokens, nil
			}
			return content.String(), tokens, nil
		}
		if content.Len() >= aiResponseLimit {
			return "", 0, fmt.Errorf("%w，响应达到 1 MiB 限制", errAIResponse)
		}
	}
	if stream.N == 0 || errors.Is(scanner.Err(), bufio.ErrTooLong) {
		return "", 0, fmt.Errorf("%w，流式响应过大", errAIResponse)
	}
	if scanner.Err() != nil {
		return "", 0, errors.New("读取模型响应失败，请检查网络和超时设置")
	}
	return "", 0, errors.New("未收到 Responses 完成事件，请检查服务类型、网络和超时设置")
}
