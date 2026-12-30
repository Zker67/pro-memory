package historycli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/Zker67/pro-memory/internal/history"
)

const historyLineLimit = 1 << 20

type historyBatchReply struct {
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Consume even a rejected line through its delimiter. An oversized request
// must neither stop the stream nor turn its suffix into another request.
func runHistoryBatch(ctx context.Context, r *history.Reader, input io.Reader, output io.Writer) error {
	reader := bufio.NewReaderSize(input, historyLineLimit+2) // allow CRLF
	writer := json.NewEncoder(output)
	for {
		line, err := reader.ReadSlice('\n')
		if err == io.EOF && len(line) == 0 {
			return nil
		}
		oversize := err == bufio.ErrBufferFull
		for err == bufio.ErrBufferFull {
			_, err = reader.ReadSlice('\n')
		}
		if err != nil && err != io.EOF {
			return errors.New("读取历史查询流失败")
		}
		if !oversize && err == nil {
			line = bytes.TrimSuffix(line[:len(line)-1], []byte("\r"))
		}
		var reply historyBatchReply
		if oversize || len(line) > historyLineLimit {
			reply.Error = "单条历史查询超过 1 MiB"
		} else if result, callErr := historyBatchRequest(ctx, r, line); callErr != nil {
			reply.Error = callErr.Error()
		} else {
			reply.Result = result
		}
		if writer.Encode(reply) != nil {
			return errors.New("写入历史查询结果失败")
		}
		if err == io.EOF {
			return nil
		}
	}
}

var errBatchRequest = errors.New("每行须为有效 JSON 请求，请检查 method 和 params")

func decodeBatchObject(data []byte, v any) bool {
	if !history.ValidRequestObject(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil
}

func historyBatchRequest(ctx context.Context, r *history.Reader, line []byte) (any, error) {
	var req struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	// Decode exactly one object. Never echo decoder errors, which can contain
	// field names, private query text or paths from the request.
	if !utf8.Valid(line) || !decodeBatchObject(bytes.TrimSpace(line), &req) {
		return nil, errBatchRequest
	}
	switch req.Method {
	case "clients":
		return historyBatchCall(ctx, req.Params, r.Clients)
	case "inspect":
		return historyBatchCall(ctx, req.Params, r.Inspect)
	case "list":
		return historyBatchCall(ctx, req.Params, r.List)
	case "search":
		return historyBatchCall(ctx, req.Params, r.Search)
	case "show":
		return historyBatchCall(ctx, req.Params, r.Show)
	case "context":
		return historyBatchCall(ctx, req.Params, r.Context)
	default:
		return nil, errBatchRequest
	}
}

// Bind directly to the same typed inputs, validation and grant checks as MCP.
func historyBatchCall[In, Out any](ctx context.Context, params json.RawMessage, read func(context.Context, In) (Out, error)) (any, error) {
	var in In
	if !decodeBatchObject(params, &in) {
		return nil, errBatchRequest
	}
	return read(ctx, in)
}
