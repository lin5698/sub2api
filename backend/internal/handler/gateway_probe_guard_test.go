//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGatewayProbeGuard(t *testing.T) {
	const chat = `{"model":"client-model","messages":[{"role":"user","content":"hi"}],"max_tokens":16}`
	const msg = `{"model":"client-model","messages":[{"role":"user","content":[{"type":"text","text":"  你好！ "}]}],"max_tokens":2}`
	const input = `{"model":"client-model","input":[{"role":"user","content":"hi"}]}`
	check := func(t *testing.T, rec *httptest.ResponseRecorder, calls, charges int) {
		t.Helper()
		require.Equal(t, http.StatusForbidden, rec.Code, "upstream=%d ledger=%d: %s", calls, charges, rec.Body.String())
		require.Contains(t, gjson.GetBytes(rec.Body.Bytes(), "error.message").String(), "probe")
		require.Contains(t, rec.Body.String(), "probe_blocked")
		require.Zero(t, calls)
		require.Zero(t, charges)
	}
	t.Run("chat", func(t *testing.T) {
		f := newSharedLockedFixture(t, true, "")
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		rec := f.serveChat(t, chat)
		check(t, rec, len(f.upstream.callList()), len(f.ledger.commands))
	})
	t.Run("native chat", func(t *testing.T) {
		f := newOpenAICCLockedFixture(t, true, "")
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		rec := serveOpenAICCLockedBody(t, f, chat)
		check(t, rec, len(f.upstream.callList()), len(f.ledger.commands))
	})
	t.Run("messages", func(t *testing.T) {
		f := newSharedLockedFixture(t, true, "")
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		rec := f.serve(t, "/v1/messages", msg, func(h *GatewayHandler, c *gin.Context) { h.Messages(c) })
		check(t, rec, len(f.upstream.callList()), len(f.ledger.commands))
		require.Equal(t, "error", gjson.GetBytes(rec.Body.Bytes(), "type").String())
	})
	t.Run("dispatch messages", func(t *testing.T) {
		f := newLockedHTTPFixture(t, false)
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		f.key.Group.AllowMessagesDispatch = true
		rec := serveOpenAIMessagesBody(t, f, msg)
		check(t, rec, len(f.upstream.calls), len(f.ledger.commands))
	})
	t.Run("responses", func(t *testing.T) {
		f := newSharedLockedFixture(t, true, "")
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		rec := f.serveResponses(t, input)
		check(t, rec, len(f.upstream.callList()), len(f.ledger.commands))
	})
	t.Run("native responses", func(t *testing.T) {
		f := newLockedHTTPFixture(t, false)
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		rec, _ := f.requestBody(t, input, nil)
		check(t, rec, len(f.upstream.calls), len(f.ledger.commands))
	})
	for _, action := range []string{"generateContent", "streamGenerateContent"} {
		t.Run(action, func(t *testing.T) {
			f := newGeminiLockedFixture(t, true, "")
			f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
			rec := f.serve(t, action)
			check(t, rec, len(f.upstream.callList()), len(f.ledger.commands))
			require.Equal(t, "PERMISSION_DENIED", gjson.GetBytes(rec.Body.Bytes(), "error.status").String())
			require.Equal(t, int64(403), gjson.GetBytes(rec.Body.Bytes(), "error.code").Int())
		})
	}
}

func TestGatewayProbeGuardLegitimateTraffic(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		disabled     bool
	}{
		{"question", `"input":"你好，今天可以帮我看一下日志吗？"`, false},
		{"multi turn", `"input":[{"role":"assistant","content":"say hi"},{"role":"user","content":"hi"}]`, false},
		{"instructions", `"input":"hi","instructions":"Translate the following into French"`, false},
		{"disabled", `"input":"hi"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLockedHTTPFixture(t, false)
			f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
			f.handler.cfg.Gateway.ProbeGuard.Enabled = !tc.disabled
			rec, _ := f.requestBody(t, `{"model":"client-model","stream":false,`+tc.fields+`}`, nil)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, f.upstream.calls, 1)
			require.Len(t, f.ledger.commands, 1)
		})
	}
}

func TestNewAPIGroupBlocksBeforeUpstream(t *testing.T) {
	for _, fields := range []string{
		`"max_tokens":16,"stream":false`,
		`"max_tokens":16`,
		`"max_tokens":16,"stream":true,"stream_options":{"include_usage":true}`,
		`"max_completion_tokens":16,"stream":false`,
	} {
		t.Run(fields, func(t *testing.T) {
			f := newOpenAICCLockedFixture(t, true, "")
			f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
			f.handler.cfg.Gateway.ProbeGuard.Enabled = false
			f.group.BlockProbes = true
			rec := serveOpenAICCLockedBody(t, f, `{"model":"client-model","messages":[{"role":"user","content":"hi"}],`+fields+`}`)
			require.Equal(t, http.StatusForbidden, rec.Code, "upstream=%d ledger=%d usage=%d", len(f.upstream.callList()), len(f.ledger.commands), len(f.logs.rows))
			require.Equal(t, "probe_blocked", gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
			require.Empty(t, f.upstream.callList())
			require.Empty(t, f.ledger.commands)
			require.Empty(t, f.logs.rows)
			require.False(t, f.key.IsProbe)
		})
	}
}

func TestGroupProbeOverridesDisabledGlobalTemplates(t *testing.T) {
	instructions, err := json.Marshal(openai.DefaultInstructions)
	require.NoError(t, err)
	for _, tc := range []struct{ name, fields string }{
		{"challenge", `"instructions":"You are a channel health-check endpoint. Answer the arithmetic challenge exactly and briefly.","max_output_tokens":50,"input":"Calculate and respond with ONLY the number, nothing else.\n\nQ: 3 + 5 = ?\nA: 8\n\nQ: 12 - 7 = ?\nA: 5\n\nQ: 4 + 2 = ?\nA:"`},
		{"account", `"instructions":` + string(instructions) + `,"stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, block := range []bool{true, false} {
				f := newLockedHTTPFixture(t, false)
				guard := config.DefaultProbeGuardConfig()
				guard.Keywords, guard.ChannelChallenge = []string{"ready"}, false
				f.cfg.Gateway.ProbeGuard = guard
				f.group.BlockProbes = block
				rec, _ := f.requestBody(t, `{"model":"client-model",`+tc.fields+`}`, nil)
				if block {
					require.Equal(t, http.StatusForbidden, rec.Code, "upstream=%d ledger=%d usage=%d", len(f.upstream.calls), len(f.ledger.commands), len(f.logs.rows))
					require.Empty(t, f.upstream.calls)
					require.Empty(t, f.ledger.commands)
					require.Empty(t, f.logs.rows)
					continue
				}
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Len(t, f.upstream.calls, 1)
				require.Len(t, f.ledger.commands, 1)
				require.Len(t, f.logs.rows, 1)
				require.True(t, f.logs.rows[0].IsProbe)
			}
		})
	}
}

func TestGatewayProbeBillingAndPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, input                                            string
		enabled, observe, block, mark, wantBlocked, wantMarked bool
	}{
		{"inherit legacy", "ping", true, true, false, false, true, false},
		{"inherit new", "health check", true, false, false, false, true, false},
		{"observe new", "health check", true, true, false, false, false, true},
		{"explicit block", "只回复 OK", false, true, true, false, true, false},
		{"block during observation", "health check", true, true, true, false, true, false},
		{"explicit mark", "hi", true, false, false, true, false, true},
		{"disabled", "hi", false, false, false, false, false, true},
		{"normal text", "hi, help with this program", true, false, true, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOpenAICCLockedFixture(t, true, "")
			guard := config.DefaultProbeGuardConfig()
			guard.Enabled, guard.ObserveNewRules = tc.enabled, tc.observe
			f.handler.cfg.Gateway.ProbeGuard = guard
			f.group.BlockProbes, f.group.ProbeMarkOnly = tc.block, tc.mark
			rec := serveOpenAICCLockedBody(t, f, `{"model":"client-model","messages":[{"role":"user","content":"`+tc.input+`"}],"stream":false}`)
			require.False(t, f.key.IsProbe)
			if tc.wantBlocked {
				require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
				require.Empty(t, f.upstream.callList())
				require.Empty(t, f.ledger.commands)
				require.Empty(t, f.logs.rows)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, f.upstream.callList(), 1)
			require.Len(t, f.ledger.commands, 1)
			require.Len(t, f.logs.rows, 1)
			require.Equal(t, tc.wantMarked, f.logs.rows[0].IsProbe)
		})
	}
}

func TestGatewayProbeCompactOriginalEnvelope(t *testing.T) {
	f := newLockedHTTPFixture(t, false)
	f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
	rec, c := f.requestBody(t, `{"model":"client-model","input":[{"type":"message","role":"user","content":"Respond with OK."},{"type":"compaction_trigger"}],"stream":true,"instructions":"You are a helpful coding assistant."}`, nil)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Equal(t, "probe_blocked", gjson.GetBytes(rec.Body.Bytes(), "error.code").Str)
	require.True(t, c.GetBool(opsStreamKey))
	require.Empty(t, f.upstream.calls)
	require.Empty(t, f.ledger.commands)
	require.Empty(t, f.logs.rows)
}

func TestGatewayProbeMarker(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		handle           func(*OpenAIGatewayHandler, *gin.Context)
	}{
		{"images", "/v1/images/generations", `{"model":"gpt-image-1","prompt":"a cute cat"}`, (*OpenAIGatewayHandler).Images},
		{"grok images", "/v1/images/generations", `{"model":"grok-imagine-image","prompt":"a cute cat"}`, (*OpenAIGatewayHandler).GrokImages},
		{"grok edits", "/v1/images/edits", `{"model":"grok-imagine-image","prompt":"change this","image":{"url":"https://fixture.invalid/a.jpg"}}`, (*OpenAIGatewayHandler).GrokImages},
		{"embeddings", "/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello world"}`, (*OpenAIGatewayHandler).Embeddings},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLockedHTTPFixture(t, false)
			f.group.AllowImageGeneration = true
			if strings.HasPrefix(tc.name, "grok") {
				f.group.Platform = service.PlatformGrok
			}
			f.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
			f.cfg.Gateway.ProbeGuard.TrustedAPIKeyIDs = []int64{f.key.ID}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)).WithContext(context.WithValue(context.Background(), ctxkey.Group, f.group))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Request.Header.Set(probeMarkerHeader, "1")
			c.Set(string(middleware.ContextKeyAPIKey), f.key)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: f.key.UserID, Concurrency: 1})
			tc.handle(f.handler, c)
			require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
			require.Equal(t, "probe_blocked", gjson.GetBytes(rec.Body.Bytes(), "error.code").Str)
			require.Empty(t, c.Request.Header.Values(probeMarkerHeader))
			require.Empty(t, f.upstream.calls)
			require.Empty(t, f.ledger.commands)
			require.Empty(t, f.logs.rows)
		})
	}
}

func TestGatewayProbeMarkerTrustAndPriority(t *testing.T) {
	for _, tc := range []struct {
		name, input                       string
		markers                           []string
		trusted, observe, blocked, marked bool
	}{
		{"verified", "custom probe", []string{"1"}, true, false, true, false},
		{"untrusted", "custom probe", []string{"1"}, false, false, false, false},
		{"repeated", "custom probe", []string{"1", "1"}, true, false, false, false},
		{"client body flag only", "custom probe", nil, true, false, false, false},
		{"observation", "custom probe", []string{"1"}, true, true, false, true},
		{"legacy still blocked", "hi", []string{"1"}, true, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLockedHTTPFixture(t, false)
			guard := config.DefaultProbeGuardConfig()
			guard.ObserveNewRules = tc.observe
			if tc.trusted {
				guard.TrustedAPIKeyIDs = []int64{f.key.ID}
			}
			f.cfg.Gateway.ProbeGuard = guard
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			body := `{"model":"client-model","input":"` + tc.input + `","stream":false,"is_channel_test":true}`
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)).WithContext(context.WithValue(context.Background(), ctxkey.Group, f.group))
			for _, m := range tc.markers {
				c.Request.Header.Add(probeMarkerHeader, m)
			}
			c.Set(string(middleware.ContextKeyAPIKey), f.key)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: f.key.UserID, Concurrency: 1})
			f.handler.Responses(c)
			require.Empty(t, c.Request.Header.Values(probeMarkerHeader))
			require.False(t, f.key.IsProbe)
			if tc.blocked {
				require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
				require.Empty(t, f.upstream.calls)
				require.Empty(t, f.ledger.commands)
				require.Empty(t, f.logs.rows)
				return
			}
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, f.upstream.calls, 1)
			require.Empty(t, f.upstream.calls[0].header.Values(probeMarkerHeader))
			require.Len(t, f.ledger.commands, 1)
			require.Len(t, f.logs.rows, 1)
			require.Equal(t, tc.marked, f.logs.rows[0].IsProbe)
		})
	}
}

func TestGatewayProbeGroupFailover(t *testing.T) {
	t.Run("native", func(t *testing.T) {
		f, second, up := newChatChainFixture(t)
		f.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		f.group.ProbeMarkOnly = true
		rec, _ := serveChatChain(t, f, false)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, []int64{81, 82}, up.calls)
		require.Len(t, f.ledger.commands, 1)
		require.Len(t, f.logs.rows, 1)
		require.Equal(t, second.ID, *f.logs.rows[0].GroupID)
		require.True(t, f.logs.rows[0].IsProbe)
		require.False(t, f.key.IsProbe)
	})
	t.Run("shared", func(t *testing.T) {
		f, second, up := newResponsesChainFixture(t)
		f.handler.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
		f.group.ProbeMarkOnly = true
		rec := f.serveChat(t, sharedLockedChatBody(false))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, 2, up.calls)
		require.Len(t, f.ledger.commands, 1)
		require.Len(t, f.logs.rows, 1)
		require.Equal(t, second.ID, *f.logs.rows[0].GroupID)
		require.True(t, f.logs.rows[0].IsProbe)
		require.False(t, f.key.IsProbe)
	})
}

type gatewayProbeOpsRepo struct {
	ingressRejectOpsRepo
	events []*service.OpsProbeEvent
}

func (r *gatewayProbeOpsRepo) BatchInsertProbeEvents(_ context.Context, events []*service.OpsProbeEvent) error {
	r.events = append(r.events, events...)
	return nil
}

func TestGatewayProbeOpsDecisions(t *testing.T) {
	for _, tc := range []struct {
		name, fields, rule, action, source string
		stream, block, mark                bool
	}{
		{"original", `"input":"hi"`, "keyword", "block", "global", false, false, false},
		{"forced stream", `"input":"health check","stream":true`, "health_check_new", "block", "group", true, true, false},
		{"observe", `"input":"health check","stream":false`, "health_check_new", "mark", "observe", false, false, false},
		{"mark only", `"input":"hi"`, "keyword", "mark", "group", false, false, true},
		{"ordinary", `"input":"Hi, how do I reset the password?"`, "", "", "", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 8)
			t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t) })
			f := newLockedHTTPFixture(t, false)
			f.cfg.Gateway.ProbeGuard = config.DefaultProbeGuardConfig()
			f.cfg.Gateway.ProbeGuard.ObserveNewRules = true
			f.group.BlockProbes, f.group.ProbeMarkOnly = tc.block, tc.mark
			repo := &gatewayProbeOpsRepo{}
			ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(middleware.ClientRequestID(), OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyAPIKey), f.key)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: f.key.UserID, Concurrency: 1})
				f.handler.Responses(c)
			})
			rec := httptest.NewRecorder()
			body := `{"model":"client-model",` + tc.fields + `}`
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)).WithContext(context.WithValue(context.Background(), ctxkey.Group, f.group))
			router.ServeHTTP(rec, req)
			var jobs []opsErrorLogJob
			for len(opsErrorLogQueue) > 0 {
				jobs = append(jobs, <-opsErrorLogQueue)
			}
			flushOpsErrorLogBatch(jobs)
			if tc.action == "block" {
				require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
				require.Empty(t, f.ledger.commands)
				require.Empty(t, f.logs.rows)
			} else {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Empty(t, repo.entries)
				require.Len(t, f.logs.rows, 1)
				require.Equal(t, tc.action == "mark", f.logs.rows[0].IsProbe)
			}
			if tc.rule == "" {
				require.Empty(t, repo.events)
				return
			}
			require.Len(t, repo.events, 1)
			e := repo.events[0]
			require.NotZero(t, e.CreatedAt)
			require.NotEmpty(t, e.RequestID)
			require.Equal(t, rec.Header().Get("X-Client-Request-ID"), e.RequestID)
			require.Equal(t, f.group.ID, e.GroupID)
			require.Equal(t, service.ContentModerationProtocolOpenAIResponses, e.Protocol)
			require.Zero(t, e.Turn)
			require.Equal(t, tc.rule, e.Rule)
			require.Equal(t, tc.source, e.Source)
			require.Equal(t, tc.action, e.Action)
			require.Equal(t, tc.stream, e.Stream)
		})
	}
}
