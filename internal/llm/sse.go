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
	// skipLF: the last line ended in CR, so a LF right after it is the
	// rest of that line end (CRLF).
	skipLF bool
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

// readLine returns the next line without its end. Lines end in LF, CRLF or
// a lone CR (the SSE spec allows all three; a CR-only stream was read as one
// line). After a CR, a LF that follows belongs to the same line end: it is
// skipped when the next line starts, so a line is never held back waiting
// for the byte after its CR.
func (s *sseReader) readLine() ([]byte, error) {
	var buf []byte
	for {
		b, err := s.r.ReadByte()
		if err != nil {
			if len(buf) > 0 && errors.Is(err, io.EOF) {
				return buf, nil // last line without an end: EOF comes next call
			}
			return nil, err
		}
		if s.skipLF {
			s.skipLF = false
			if b == '\n' {
				continue
			}
		}
		switch b {
		case '\n':
			return buf, nil
		case '\r':
			s.skipLF = true
			return buf, nil
		}
		if len(buf) >= maxSSELine {
			return nil, errLineTooLong
		}
		buf = append(buf, b)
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
