package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/ogen-go/ogen/validate"
)

// APIError は Backlog API エラー
type APIError struct {
	StatusCode int
	Errors     []ErrorDetail `json:"errors"`
}

// ErrorDetail はエラー詳細
type ErrorDetail struct {
	Message  string `json:"message"`
	Code     int    `json:"code"`
	MoreInfo string `json:"moreInfo"`
}

func (e *APIError) Error() string {
	if len(e.Errors) > 0 && e.Errors[0].MoreInfo != "" {
		return fmt.Sprintf("Backlog API error: %s (code: %d): %s", e.Errors[0].Message, e.Errors[0].Code, e.Errors[0].MoreInfo)
	}
	if len(e.Errors) > 0 {
		return fmt.Sprintf("Backlog API error: %s (code: %d)", e.Errors[0].Message, e.Errors[0].Code)
	}
	return fmt.Sprintf("Backlog API error: status %d", e.StatusCode)
}

// CheckResponse はレスポンスをチェックし、エラーがあれば返す
func CheckResponse(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	apiErr := &APIError{StatusCode: resp.StatusCode}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return apiErr
	}

	apiErr.Errors = parseAPIErrorDetails(body)

	return apiErr
}

// parseAPIErrorDetails は Backlog API のエラー形式 ({"errors": [...]}) をパースする。
// Backlog のエラー JSON でない場合は nil を返す。
func parseAPIErrorDetails(body []byte) []ErrorDetail {
	var errResp struct {
		Errors []ErrorDetail `json:"errors"`
	}
	if json.Unmarshal(body, &errResp) != nil {
		return nil
	}
	return errResp.Errors
}

// DecodeResponse はレスポンスをデコードする
func DecodeResponse(resp *http.Response, v interface{}) error {
	if err := CheckResponse(resp); err != nil {
		return err
	}

	if v == nil {
		return nil
	}

	return json.NewDecoder(resp.Body).Decode(v)
}

// errorBodyLimit はエラー応答本文をバッファリングする際の上限バイト数 (1 MiB)。
const errorBodyLimit = 1 << 20

// errorBody はメモリ上にバッファリングしたエラー応答本文。
// Close は何もしないため、ogen 生成コードが Close した後も data を参照できる。
type errorBody struct {
	*bytes.Reader
	data []byte
}

// Close は何もしない。
func (b *errorBody) Close() error { return nil }

// errorBufferingClient は ogen 生成クライアントに渡す ht.Client ラッパー。
// 2xx 以外の応答本文を読み取ってメモリ上に保持し、AsAPIError が後から解析できるようにする。
// 2xx 応答（ストリーミングダウンロードを含む）には一切手を加えない。
type errorBufferingClient struct {
	base *http.Client
}

// Do は base でリクエストを送信し、2xx 以外の応答本文を errorBody に差し替えて返す。
func (c *errorBufferingClient) Do(r *http.Request) (*http.Response, error) {
	resp, err := c.base.Do(r)
	if err != nil {
		return resp, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp, nil
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, errorBodyLimit))
	_ = resp.Body.Close()
	if readErr != nil {
		data = nil
	}
	resp.Body = &errorBody{Reader: bytes.NewReader(data), data: data}
	return resp, nil
}

// AsAPIError は err から *APIError を取り出す。
// 手書き thin client の *APIError はそのまま返し、ogen 生成クライアントの
// *validate.UnexpectedStatusCodeError は応答本文を解析して *APIError に変換する。
func AsAPIError(err error) (*APIError, bool) {
	if err == nil {
		return nil, false
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}

	var ue *validate.UnexpectedStatusCodeError
	if !errors.As(err, &ue) {
		return nil, false
	}

	out := &APIError{StatusCode: ue.StatusCode}
	if ue.Payload == nil || ue.Payload.Body == nil {
		return out, true
	}

	var data []byte
	if eb, ok := ue.Payload.Body.(*errorBody); ok {
		// Reader は読まずに data を使うため、繰り返し呼んでも同じ内容が得られる
		data = eb.data
	} else {
		read, readErr := io.ReadAll(io.LimitReader(ue.Payload.Body, errorBodyLimit))
		if readErr == nil {
			data = read
			// 次回の呼び出しでも同じ内容を得られるよう本文を差し替える
			ue.Payload.Body = &errorBody{Reader: bytes.NewReader(read), data: read}
		}
	}
	out.Errors = parseAPIErrorDetails(data)
	return out, true
}
