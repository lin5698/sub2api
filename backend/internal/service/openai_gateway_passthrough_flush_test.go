package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type passthroughFlushTestWriter struct {
	gin.ResponseWriter
	recorder         *httptest.ResponseRecorder
	failAfterWrites  int
	successfulWrites int
	failedWrites     int
	flushBodyLengths []int
}

func (w *passthroughFlushTestWriter) Write(data []byte) (int, error) {
	if w.failAfterWrites >= 0 && w.successfulWrites >= w.failAfterWrites {
		w.failedWrites++
		return 0, errors.New("client disconnected")
	}
	n, err := w.ResponseWriter.Write(data)
	if err == nil {
		w.successfulWrites++
	}
	return n, err
}

func (w *passthroughFlushTestWriter) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

func (w *passthroughFlushTestWriter) Flush() {
	w.ResponseWriter.Flush()
	w.flushBodyLengths = append(w.flushBodyLengths, w.recorder.Body.Len())
}

type passthroughFlushTestErrorBody struct {
	payload []byte
	err     error
	sent    bool
}

func (r *passthroughFlushTestErrorBody) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		return copy(p, r.payload), nil
	}
	return 0, r.err
}

func (r *passthroughFlushTestErrorBody) Close() error { return nil }

func runPassthroughFlushTest(
	t *testing.T,
	body io.ReadCloser,
	failAfterWrites int,
	setups ...func(*gin.Context),
) (*openaiStreamingResultPassthrough, *httptest.ResponseRecorder, *passthroughFlushTestWriter, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	writer := &passthroughFlushTestWriter{
		ResponseWriter:  c.Writer,
		recorder:        recorder,
		failAfterWrites: failAfterWrites,
	}
	c.Writer = writer
	for _, setup := range setups {
		setup(c)
	}

	svc := &OpenAIGatewayService{cfg: &config.Config{
		Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize},
	}}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       body,
	}
	result, err := svc.handleStreamingResponsePassthrough(
		context.Background(),
		resp,
		c,
		&Account{ID: 1, Platform: PlatformOpenAI, Name: "flush-test"},
		time.Now(),
		"",
		"",
	)
	return result, recorder, writer, err
}

func TestOpenAIStreamingPassthroughFlushesAtCompleteEventBoundaries(t *testing.T) {
	firstEvent := "event: response.output_text.delta\n" +
		"id: event-1\n" +
		`data: {"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
	heartbeat := ": keepalive\n\n"
	terminalEvent := "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_flush","usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}}` + "\n\n"
	upstream := firstEvent + heartbeat + terminalEvent

	result, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, upstream, recorder.Body.String())
	require.Equal(t, []int{
		len(firstEvent),
		len(firstEvent) + len(heartbeat),
		len(upstream),
	}, writer.flushBodyLengths)
	require.Equal(t, 3, result.usage.InputTokens)
	require.Equal(t, 2, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughKeepsPreamblePendingUntilFirstOutputBoundary(t *testing.T) {
	preamble := "event: response.created\n" +
		`data: {"type":"response.created","response":{"id":"resp_pending"}}` + "\n\n" +
		": waiting\n\n"
	firstOutput := `data: {"type":"response.output_text.delta","delta":"ready"}` + "\n\n"
	terminalEvent := `data: {"type":"response.completed","response":{"id":"resp_pending","usage":{"input_tokens":4,"output_tokens":1,"total_tokens":5}}}` + "\n\n"
	upstream := preamble + firstOutput + terminalEvent

	_, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.NoError(t, err)
	require.Equal(t, upstream, recorder.Body.String())
	require.Equal(t, []int{
		len(preamble) + len(firstOutput),
		len(upstream),
	}, writer.flushBodyLengths)
}

func TestOpenAIStreamingPassthroughFlushesTerminalEventAtEOFWithoutBlankLine(t *testing.T) {
	upstream := "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_eof","usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}}`
	wantBody := upstream + "\n"

	result, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, wantBody, recorder.Body.String())
	require.Equal(t, []int{len(wantBody)}, writer.flushBodyLengths)
	require.Equal(t, 5, result.usage.InputTokens)
	require.Equal(t, 2, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughFailedBeforeOutputCanStillFailOverWithoutFlush(t *testing.T) {
	upstream := "event: response.created\n" +
		`data: {"type":"response.created","response":{"id":"resp_failover"}}` + "\n\n" +
		"event: response.failed\n" +
		`data: {"type":"response.failed","error":{"code":"server_error","message":"upstream processing failed"}}` + "\n\n"

	_, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.ErrorAs(t, err, &failoverErr)
	require.Empty(t, recorder.Body.String())
	require.Empty(t, writer.flushBodyLengths)
}

func TestOpenAIStreamingPassthroughNonRetryableFailedBeforeOutputFlushesAtBoundary(t *testing.T) {
	upstream := "event: response.failed\n" +
		`data: {"type":"response.failed","error":{"code":"content_policy","message":"request blocked by policy"},"usage":{"input_tokens":6,"output_tokens":0,"total_tokens":6}}` + "\n\n"

	result, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.NotNil(t, result)
	require.Equal(t, upstream, recorder.Body.String())
	require.Equal(t, []int{len(upstream)}, writer.flushBodyLengths)
	require.Equal(t, 6, result.usage.InputTokens)
	require.Zero(t, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughBareErrorTerminatesBeforeDone(t *testing.T) {
	errorEvent := "event: error\n" +
		`data: {"type":"error","error":{"code":"content_policy","message":"request blocked by policy"},"usage":{"input_tokens":6,"output_tokens":0,"total_tokens":6}}` + "\n\n"
	upstream := errorEvent + "data: [DONE]\n\n"

	result, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.NotNil(t, result)
	body := recorder.Body.String()
	require.NotContains(t, body, `"type":"error"`)
	require.Equal(t, 1, strings.Count(body, `"type":"response.failed"`))
	require.Contains(t, body, `"status":"failed"`)
	require.NotContains(t, body, "[DONE]")
	require.Equal(t, []int{len(body)}, writer.flushBodyLengths)
	require.Equal(t, 6, result.usage.InputTokens)
	require.Zero(t, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughBareErrorDrainsAuthoritativeFailedUsage(t *testing.T) {
	errorEvent := "event: error\n" +
		`data: {"type":"error","error":{"code":"content_policy","message":"request blocked by policy"}}` + "\n\n"
	failedEvent := "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"id":"resp_failed","usage":{"input_tokens":9,"output_tokens":2},"error":{"code":"content_policy","message":"request blocked by policy"}}}` + "\n\n"
	upstream := errorEvent + failedEvent + "data: [DONE]\n\n"

	result, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.Error(t, err)
	require.NotNil(t, result)
	body := recorder.Body.String()
	require.NotContains(t, body, `"type":"error"`)
	require.Equal(t, 1, strings.Count(body, `"type":"response.failed"`))
	require.Contains(t, body, `"id":"resp_failed"`)
	require.NotContains(t, body, "[DONE]")
	require.Equal(t, []int{len(body)}, writer.flushBodyLengths)
	require.Equal(t, 9, result.usage.InputTokens)
	require.Equal(t, 2, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughFailedAfterOutputFlushesAtBoundaryAndKeepsUsage(t *testing.T) {
	firstOutput := `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	failedEvent := "event: response.failed\n" +
		`data: {"type":"response.failed","error":{"code":"server_error","message":"upstream processing failed"},"usage":{"input_tokens":7,"output_tokens":2,"total_tokens":9}}` + "\n\n"
	upstream := firstOutput + failedEvent

	result, recorder, writer, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(upstream)), -1)

	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr))
	require.NotNil(t, result)
	require.Equal(t, upstream, recorder.Body.String())
	require.Equal(t, []int{len(firstOutput), len(upstream)}, writer.flushBodyLengths)
	require.Equal(t, 7, result.usage.InputTokens)
	require.Equal(t, 2, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughClientDisconnectStillDrainsTerminalUsage(t *testing.T) {
	firstOutput := `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	terminalEvent := `data: {"type":"response.completed","response":{"id":"resp_drain","usage":{"input_tokens":11,"output_tokens":4,"total_tokens":15}}}` + "\n\n"

	result, recorder, writer, err := runPassthroughFlushTest(
		t,
		io.NopCloser(strings.NewReader(firstOutput+terminalEvent)),
		2,
	)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, firstOutput, recorder.Body.String())
	require.Equal(t, []int{len(firstOutput)}, writer.flushBodyLengths)
	require.Equal(t, 1, writer.failedWrites)
	require.Equal(t, 11, result.usage.InputTokens)
	require.Equal(t, 4, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughScannerErrorFlushesWrittenResidual(t *testing.T) {
	upstream := []byte(`data: {"type":"response.output_text.delta","delta":"partial"}`)
	readErr := errors.New("upstream read failed")

	_, recorder, writer, err := runPassthroughFlushTest(t, &passthroughFlushTestErrorBody{
		payload: upstream,
		err:     readErr,
	}, -1)

	require.ErrorIs(t, err, readErr)
	wantBody := string(upstream) + "\n\n" // 残片以空行结束，不与后续终态粘连
	require.Equal(t, wantBody, recorder.Body.String())
	require.Equal(t, []int{len(wantBody)}, writer.flushBodyLengths)
}

func TestOpenAIStreamingPassthroughNamespaceRestoreErrorFlushesWrittenResidualOnce(t *testing.T) {
	writtenPrefix := `data: {"type":"response.output_text.delta","delta":"prefix"}` + "\n"
	overflowData := `data: {"type":"response.output_text.delta","delta":"not-written","overflow":1e1000}`

	_, recorder, writer, err := runPassthroughFlushTest(
		t,
		io.NopCloser(strings.NewReader(writtenPrefix+overflowData)),
		-1,
		func(c *gin.Context) {
			setOpenAIResponsesNamespaceNames(c, map[string]apicompat.ResponsesNamespaceName{
				"collaboration__spawn_agent": {Namespace: "collaboration", Name: "spawn_agent"},
			})
		},
	)

	require.ErrorContains(t, err, "restore OpenAI passthrough namespace response")
	require.Equal(t, writtenPrefix, recorder.Body.String())
	require.Equal(t, []int{len(writtenPrefix)}, writer.flushBodyLengths)
}

func TestOpenAIStreamingPassthroughBlankWriteFailureDoesNotFlushAndStillDrainsUsage(t *testing.T) {
	writtenDataLine := `data: {"type":"response.output_text.delta","delta":"partial"}` + "\n"
	terminalEvent := `data: {"type":"response.completed","response":{"id":"resp_blank_failure","usage":{"input_tokens":13,"output_tokens":5,"total_tokens":18}}}` + "\n\n"

	result, recorder, writer, err := runPassthroughFlushTest(
		t,
		io.NopCloser(strings.NewReader(writtenDataLine+"\n"+terminalEvent)),
		1,
	)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, writtenDataLine, recorder.Body.String())
	require.Empty(t, writer.flushBodyLengths)
	require.Equal(t, 1, writer.successfulWrites)
	require.Equal(t, 1, writer.failedWrites)
	require.Equal(t, 13, result.usage.InputTokens)
	require.Equal(t, 5, result.usage.OutputTokens)
}

func TestOpenAIStreamingPassthroughDeterministicInputErrorReachesClient(t *testing.T) {
	const message = "The request could not be processed. Please review your input and try again."
	created := "event: response.created\n" +
		`data: {"type":"response.created","response":{"id":"resp_input","status":"in_progress","output":[]}}` + "\n\n"
	for _, tt := range []struct{ name, event string }{
		{"response.failed", "event: response.failed\n" +
			`data: {"type":"response.failed","response":{"id":"resp_input","status":"failed","error":{"code":"invalid_prompt","message":"` + message + `"}}}` + "\n\n"},
		{"nested error", "event: error\n" +
			`data: {"type":"error","error":{"code":"invalid_prompt","message":"` + message + `"}}` + "\n\n"},
		{"flat error", "event: error\n" +
			`data: {"type":"error","code":"invalid_prompt","message":"` + message + `","param":null}` + "\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, recorder, _, err := runPassthroughFlushTest(t, io.NopCloser(strings.NewReader(created+tt.event)), -1)

			require.Error(t, err)
			var failoverErr *UpstreamFailoverError
			require.False(t, errors.As(err, &failoverErr), "输入错误不得换号")
			body := recorder.Body.String()
			require.Equal(t, 1, strings.Count(body, `"type":"response.failed"`))
			require.Contains(t, body, `"code":"invalid_prompt"`)
			require.Contains(t, body, `"message":"`+message+`"`)
		})
	}
}

func TestOpenAIStreamingPassthroughBareErrorFollowedByCompletedUsesCompletedTerminal(t *testing.T) {
	delta := "event: response.output_text.delta\n" +
		`data: {"type":"response.output_text.delta","delta":"hi"}` + "\n\n"
	errorEvent := "event: error\n" +
		`data: {"type":"error","error":{"code":"transient","message":"retrying"}}` + "\n\n"
	for _, terminal := range []string{"response.completed", "response.done"} {
		for _, prefix := range []struct{ name, body string }{{"before output", ""}, {"after output", delta}} {
			t.Run(terminal+"/"+prefix.name, func(t *testing.T) {
				completed := "event: " + terminal + "\n" +
					`data: {"type":"` + terminal + `","response":{"id":"resp_recovered","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"

				result, recorder, _, err := runPassthroughFlushTest(t,
					io.NopCloser(strings.NewReader(prefix.body+errorEvent+completed)), -1)

				require.NoError(t, err)
				require.NotNil(t, result)
				require.Equal(t, 7, result.usage.InputTokens)
				require.Equal(t, 3, result.usage.OutputTokens)
				require.Equal(t, prefix.body+completed, recorder.Body.String(), "只丢弃被推翻的 error 帧，终止事件须连同 event 行原样转发")
			})
		}
	}
}

// 裸 error 之后的帧先扣留：completed/done 推翻 error 时按原序补发，客户端看到除 error
// 帧以外的全部内容；流真正失败时丢弃，客户端所见与此前一致。
func TestOpenAIStreamingPassthroughHoldsFramesAfterBareError(t *testing.T) {
	delta := func(text string) string {
		return "event: response.output_text.delta\n" +
			`data: {"type":"response.output_text.delta","delta":"` + text + `"}` + "\n\n"
	}
	errorFrame := "event: error\n" + `data: {"type":"error","error":{"code":"transient","message":"retrying"}}` + "\n\n"
	held := "id: 7\n" + delta("LATE") + `data: {"type":"response.output_text.delta","delta":"UNTYPED"}` + "\n\n" +
		"event: response.output_item.done\n" +
		`data: {"type":"response.output_item.done","item":{"type":"message","content":[{"type":"output_text","text":"ITEM"}]}}` + "\n\n"
	failed := "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"server_error","message":"boom"}}}` + "\n\n"

	for _, prefix := range []struct{ name, body string }{{"before output", ""}, {"after output", delta("hi")}} {
		for _, terminal := range []string{"response.completed", "response.done"} {
			completed := "event: " + terminal + "\n" +
				`data: {"type":"` + terminal + `","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
			t.Run(prefix.name+"/"+terminal, func(t *testing.T) {
				result, recorder, _, err := runPassthroughFlushTest(t,
					io.NopCloser(strings.NewReader(prefix.body+errorFrame+held+errorFrame+delta("LAST")+completed)), -1)
				require.NoError(t, err)
				require.Equal(t, 7, result.usage.InputTokens)
				require.Equal(t, prefix.body+held+delta("LAST")+completed, recorder.Body.String())
			})
		}
	}

	t.Run("response.failed", func(t *testing.T) {
		_, recorder, _, err := runPassthroughFlushTest(t,
			io.NopCloser(strings.NewReader(delta("hi")+errorFrame+held+failed)), -1)
		require.Error(t, err)
		require.Equal(t, delta("hi")+failed, recorder.Body.String())
	})
	t.Run("eof", func(t *testing.T) {
		_, recorder, _, err := runPassthroughFlushTest(t,
			io.NopCloser(strings.NewReader(delta("hi")+errorFrame+": ping\n\n"+held)), -1)
		require.Error(t, err)
		body := recorder.Body.String()
		require.True(t, strings.HasPrefix(body, delta("hi")+": ping\n\nevent: response.failed\n"), "注释心跳照常转发: %q", body)
		require.Equal(t, 1, strings.Count(body, `"type":"response.failed"`))
		require.NotContains(t, body, "LATE")
	})
	t.Run("held bytes above the bound fail the stream", func(t *testing.T) {
		big := delta(strings.Repeat("x", 1<<20))
		completed := "event: response.completed\n" +
			`data: {"type":"response.completed","response":{"id":"r","status":"completed","output":[],"usage":{"input_tokens":7,"output_tokens":3}}}` + "\n\n"
		result, recorder, _, err := runPassthroughFlushTest(t,
			io.NopCloser(strings.NewReader(delta("hi")+errorFrame+strings.Repeat(big, 9)+completed)), -1)
		require.Error(t, err)
		require.Equal(t, 7, result.usage.InputTokens, "失败流的已计量用量仍须保留")
		body := recorder.Body.String()
		require.True(t, strings.HasPrefix(body, delta("hi")+"event: response.failed\n"))
		require.Equal(t, 1, strings.Count(body, `"type":"response.failed"`))
		require.NotContains(t, body, "response.completed")
		require.NotContains(t, body, "xxxx")
	})
}

// overlapDetectingWriter 让失败终态的写入跨过一次心跳间隔，并记录是否有别的写入与它重叠。
type overlapDetectingWriter struct {
	gin.ResponseWriter
	busy       atomic.Bool
	overlapped atomic.Bool
}

func (w *overlapDetectingWriter) Write(data []byte) (int, error) {
	if !w.busy.CompareAndSwap(false, true) {
		w.overlapped.Store(true)
		return len(data), nil
	}
	defer w.busy.Store(false)
	if bytes.Contains(data, []byte("response.failed")) {
		time.Sleep(1300 * time.Millisecond)
	}
	return w.ResponseWriter.Write(data)
}

func (w *overlapDetectingWriter) WriteString(data string) (int, error) { return w.Write([]byte(data)) }

func TestOpenAIStreamingPassthroughStopsKeepaliveBeforeFailedTerminal(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	writer := &overlapDetectingWriter{ResponseWriter: c.Writer}
	c.Writer = writer
	svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{
		MaxLineSize: defaultMaxLineSize, StreamKeepaliveInterval: 1,
	}}}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader("event: error\n" +
			`data: {"type":"error","code":"invalid_prompt","message":"please try again"}` + "\n\n")),
	}

	_, err := svc.handleStreamingResponsePassthrough(context.Background(), resp, c,
		&Account{ID: 1, Platform: PlatformOpenAI, Name: "keepalive-test"}, time.Now(), "", "")

	require.Error(t, err)
	require.False(t, writer.overlapped.Load(), "心跳不得与失败终态并发写同一个 ResponseWriter")
	require.Equal(t, 1, strings.Count(recorder.Body.String(), `"type":"response.failed"`))
}
