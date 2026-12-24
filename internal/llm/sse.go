// Package llm benchmarks OpenAI-compatible streaming chat endpoints
// (POST {base}/chat/completions with stream=true): time to first token,
// inter-token latency, end-to-end latency and output tokens per second,
// swept over several concurrency levels.
package llm

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// maxSSELine bounds one SSE line so a broken server cannot exhaust memory.
const maxSSELine = 1 << 20

// sseReader reads Server-Sent Events: "data:" lines (several per event are
// joined with "\n"), comments (":" lines, used as keep-alives), other fields
// (event:, id:, retry:) ignored, and a blank line ends an event.
type sseReader struct {
	r    *bufio.Reader
	data bytes.Buffer
	has  bool
}

func newSSEReader(r io.Reader) *sseReader {
	return &sseReader{r: bufio.NewReaderSize(r, 32<<10)}
}

var errLineTooLong = errors.New("SSE line longer than 1 MiB")

// next returns the data of the next event. io.EOF means the stream ended
// cleanly after the last complete event; a partial event at EOF is returned
// first (some servers omit the final blank line).
func (s *sseReader) next() ([]byte, error) {
	for {
		line, err := s.readLine()
		if err != nil {
			if errors.Is(err, io.EOF) && s.has {
				s.has = false
				return s.data.Bytes(), nil
			}
			return nil, err
		}
		if len(line) == 0 {
			if s.has {
				s.has = false
				return s.data.Bytes(), nil
			}
			continue
		}
		if line[0] == ':' {
			continue // comment / keep-alive
		}
		field, value := line, []byte(nil)
		if i := bytes.IndexByte(line, ':'); i >= 0 {
			field, value = line[:i], line[i+1:]
			if len(value) > 0 && value[0] == ' ' {
				value = value[1:]
			}
		}
		if string(field) != "data" {
			continue
		}
		if !s.has {
			s.data.Reset()
			s.has = true
		} else {
			s.data.WriteByte('\n')
		}
		s.data.Write(value)
	}
}

func (s *sseReader) readLine() ([]byte, error) {
	var buf []byte
	for {
		chunk, err := s.r.ReadSlice('\n')
		if len(buf)+len(chunk) > maxSSELine {
			return nil, errLineTooLong
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			buf = append(buf, chunk...)
			continue
		}
		if err != nil {
			if len(chunk) == 0 && len(buf) == 0 {
				return nil, err
			}
			if !errors.Is(err, io.EOF) {
				return nil, err
			}
			// last line without a newline: treat as a line, EOF comes next call
		}
		if buf != nil {
			chunk = append(buf, chunk...)
		}
		chunk = bytes.TrimRight(chunk, "\r\n")
		return chunk, nil
	}
}

// chunk is the part of a chat.completion.chunk we read.
type chunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int64 `json:"prompt_tokens"`
		CompletionTokens int64 `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func parseChunk(b []byte) (chunk, error) {
	var c chunk
	err := json.Unmarshal(b, &c)
	return c, err
}
