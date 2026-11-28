package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

const maxMessageSize = 64 << 20

type wireMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Serve handles LSP messages until EOF or an exit notification.
func Serve(input io.Reader, output io.Writer, handler *protocol.Handler) (int, error) {
	reader := bufio.NewReader(input)
	shutdownReceived := false
	serverRequestID := 0
	for {
		payload, err := readFrame(reader)
		if err == io.EOF {
			return 0, nil
		}
		if err != nil {
			return 1, err
		}

		var message wireMessage
		if err := json.Unmarshal(payload, &message); err != nil {
			if writeErr := writeResponse(output, nil, nil, &rpcError{Code: -32700, Message: "parse error"}); writeErr != nil {
				return 1, writeErr
			}
			continue
		}
		if message.JSONRPC != "2.0" {
			if hasRequestID(message.ID) {
				if err := writeResponse(output, message.ID, nil, &rpcError{Code: -32600, Message: "invalid request"}); err != nil {
					return 1, err
				}
			}
			continue
		}
		if message.Method == protocol.MethodExit {
			if shutdownReceived {
				return 0, nil
			}
			return 1, nil
		}
		if message.Method == "" {
			if len(message.Result) > 0 || len(message.Error) > 0 || !hasRequestID(message.ID) {
				continue
			}
			if err := writeResponse(output, message.ID, nil, &rpcError{Code: -32600, Message: "invalid request"}); err != nil {
				return 1, err
			}
			continue
		}

		var outgoingErr error
		context := &glsp.Context{
			Method: message.Method,
			Params: message.Params,
			Notify: func(method string, params any) {
				if outgoingErr == nil {
					outgoingErr = writeNotification(output, method, params)
				}
			},
			Call: func(method string, params any, _ any) {
				if outgoingErr == nil {
					serverRequestID++
					outgoingErr = writeRequest(output, fmt.Sprintf("cicode-server-%d", serverRequestID), method, params)
				}
			},
		}
		result, validMethod, validParams, handlerErr := handler.Handle(context)
		if outgoingErr != nil {
			return 1, outgoingErr
		}
		if !hasRequestID(message.ID) {
			continue
		}

		var responseError *rpcError
		if !validMethod {
			responseError = &rpcError{Code: -32601, Message: "method not found"}
		} else if !validParams {
			responseError = &rpcError{Code: -32602, Message: "invalid params"}
		} else if handlerErr != nil {
			responseError = &rpcError{Code: -32603, Message: handlerErr.Error()}
		}
		if responseError != nil {
			if err := writeResponse(output, message.ID, nil, responseError); err != nil {
				return 1, err
			}
		} else if err := writeResponse(output, message.ID, result, nil); err != nil {
			return 1, err
		}
		if message.Method == protocol.MethodShutdown && responseError == nil {
			shutdownReceived = true
		}
	}
}

func readFrame(reader *bufio.Reader) ([]byte, error) {
	contentLength := -1
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			if err == io.EOF && line == "" {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("read LSP header: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			parsed, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || parsed < 0 || parsed > maxMessageSize {
				return nil, fmt.Errorf("invalid LSP content length %q", value)
			}
			contentLength = parsed
		}
	}
	if contentLength < 0 {
		return nil, fmt.Errorf("missing LSP Content-Length header")
	}
	payload := make([]byte, contentLength)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return nil, fmt.Errorf("read LSP message: %w", err)
	}
	return payload, nil
}

func writeResponse(output io.Writer, id json.RawMessage, result any, responseError *rpcError) error {
	message := map[string]any{"jsonrpc": "2.0", "id": id}
	if responseError != nil {
		message["error"] = responseError
	} else {
		message["result"] = result
	}
	return writeMessage(output, message)
}

func writeNotification(output io.Writer, method string, params any) error {
	return writeMessage(output, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func writeRequest(output io.Writer, id, method string, params any) error {
	return writeMessage(output, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func writeMessage(output io.Writer, message any) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	return writeFrame(output, payload)
}

func writeFrame(output io.Writer, payload []byte) error {
	header := fmt.Appendf(nil, "Content-Length: %d\r\n\r\n", len(payload))
	if err := writeAll(output, header); err != nil {
		return err
	}
	return writeAll(output, payload)
}

func writeAll(output io.Writer, data []byte) error {
	for len(data) > 0 {
		written, err := output.Write(data)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		data = data[written:]
	}
	return nil
}

func hasRequestID(id json.RawMessage) bool {
	return len(id) > 0 && !bytes.Equal(bytes.TrimSpace(id), []byte("null"))
}
