package alert

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

func TestDingTalkOfficialSigning(t *testing.T) {
	fixed := time.UnixMilli(1700000000123)
	secret := "SEC-official-secret"
	signed := SignDingTalkURL("https://oapi.dingtalk.com/robot/send?access_token=abc", secret, fixed)

	u, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	q := u.Query()
	if q.Get("nonce") != "" {
		t.Fatalf("DingTalk official spec must NOT include nonce param, got %q", signed)
	}
	if q.Get("timestamp") != "1700000000123" {
		t.Fatalf("unexpected timestamp: %s", q.Get("timestamp"))
	}

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("1700000000123\n" + secret))
	wantSign := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if q.Get("sign") != wantSign {
		t.Fatalf("sign mismatch: got %q, want %q", q.Get("sign"), wantSign)
	}
}

func TestTruncateUTF8BytesNeverSplitsRunes(t *testing.T) {
	// 2000 个中文字符 = 6000 UTF-8 字节，超过企业微信 3900 字节预算
	big := strings.Repeat("告警内容测试", 1000)
	got := TruncateUTF8Bytes(big, wecomMaxBytes)
	if len(got) > wecomMaxBytes {
		t.Fatalf("expected <= %d bytes, got %d", wecomMaxBytes, len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatal("truncated string is not valid UTF-8")
	}
}

func TestNotifierWeComAndFeishuDelivery(t *testing.T) {
	var received []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		received = append(received, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"errcode": 0, "errmsg": "ok"}`))
	}))
	defer srv.Close()

	n := NewNotifier()
	msg := NotificationMessage{
		Title:      "CPU 温度告警",
		Status:     model.AlertStatusFiring,
		Severity:   "warning",
		RuleName:   "CpuTemperatureHigh",
		Target:     "10.20.0.12",
		Summary:    "CPU 温度 93.5°C 超过阈值 90.0°C",
		OccurredAt: time.Now(),
	}

	err := n.Send(context.Background(), model.NotificationChannel{
		Name: "企微群", Type: model.ChannelWeCom, Config: map[string]string{"webhook_url": srv.URL},
	}, msg)
	if err != nil {
		t.Fatalf("WeCom send failed: %v", err)
	}

	err = n.Send(context.Background(), model.NotificationChannel{
		Name: "飞书群", Type: model.ChannelFeishu, Config: map[string]string{"webhook_url": srv.URL, "secret": "fs-sec"},
	}, msg)
	if err != nil {
		t.Fatalf("Feishu send failed: %v", err)
	}

	if len(received) != 2 {
		t.Fatalf("expected 2 webhook calls, got %d", len(received))
	}
	if received[0]["msgtype"] != "markdown" {
		t.Fatalf("unexpected wecom payload: %+v", received[0])
	}
	if received[1]["msg_type"] != "text" || received[1]["sign"] == "" {
		t.Fatalf("expected signed feishu payload, got %+v", received[1])
	}
}

func TestEvalRuleOnBatchAndScope(t *testing.T) {
	cpuTemp := 94.2
	batch := model.TelemetryBatch{
		BMCIP: "10.20.0.15",
		Zone:  "idc1-oob",
		Scrape: model.ScrapeInfo{
			Status: model.StatusUp,
		},
		Summary: model.HostSummary{
			MaxCPUTempC: &cpuTemp,
		},
		Sensors: []model.SensorReading{
			{Name: "FAN1", Category: model.CategoryFan, State: model.SensorStateCritical},
		},
	}

	ok, val, _ := EvalRuleOnBatch(model.AlertRule{MetricType: "cpu_temp_high", Threshold: 90}, batch)
	if !ok || val == nil || *val != 94.2 {
		t.Fatalf("expected cpu_temp_high match, got %v %v", ok, val)
	}

	ok, _, _ = EvalRuleOnBatch(model.AlertRule{MetricType: "fan_sensor_critical"}, batch)
	if !ok {
		t.Fatal("expected fan_sensor_critical match")
	}

	if !MatchScope(map[string]string{"zone_name": "idc1-oob"}, map[string]string{"zone_name": "idc1-oob", "bmc_ip": "10.20.0.15"}) {
		t.Fatal("expected scope match")
	}
	if MatchScope(map[string]string{"zone_name": "idc2-oob"}, map[string]string{"zone_name": "idc1-oob"}) {
		t.Fatal("expected scope mismatch")
	}
}
