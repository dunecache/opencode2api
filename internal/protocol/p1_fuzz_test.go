package protocol

import (
	"bytes"
	"testing"
)

// FuzzConvertResponseNeverPanics feeds arbitrary bytes through every response
// conversion pair. Malformed input must produce an error, never a panic.
func FuzzConvertResponseNeverPanics(f *testing.F) {
	f.Add([]byte(`{"id":"x","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	f.Add([]byte(`{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	f.Add([]byte(`{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	f.Add([]byte(`not json`))
	f.Add([]byte{})

	protocols := []Protocol{Chat, Responses, Anthropic}
	f.Fuzz(func(t *testing.T, body []byte) {
		for _, from := range protocols {
			for _, to := range protocols {
				_, _ = ConvertResponse(from, to, body)
			}
			_ = RenameResponseTool(body, from, nil)
		}
	})
}

// FuzzCollapseStreamNeverPanics feeds arbitrary SSE bytes to the non-streaming
// collapse path, which must fail closed instead of panicking.
func FuzzCollapseStreamNeverPanics(f *testing.F) {
	f.Add([]byte("data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"},\"finish_reason\":null}]}\n\ndata: [DONE]\n\n"))
	f.Add([]byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"))
	f.Add([]byte("event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{}}\n\n"))
	f.Add([]byte("data: not-json\n\n"))
	f.Add([]byte{})

	protocols := []Protocol{Chat, Responses, Anthropic}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, protocol := range protocols {
			_, _ = CollapseStream(bytes.NewReader(data), protocol, "model")
		}
	})
}
