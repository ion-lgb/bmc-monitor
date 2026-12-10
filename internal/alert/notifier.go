package alert

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ion-lgb/bmc-monitor/internal/model"
)

const wecomMaxBytes = 3900 // 企业微信 markdown 上限 4096 字节，留足 JSON 与前缀余量

// Notifier 封装钉钉、企业微信、飞书、通用 Webhook 与 SMTP 多渠道告警投递。
type Notifier struct {
	client *http.Client
	nowFn  func() time.Time
}

func NewNotifier() *Notifier {
	return &Notifier{
		client: &http.Client{Timeout: 10 * time.Second},
		nowFn:  time.Now,
	}
}

// NotificationMessage 表示待推送的一条告警或恢复通知。
type NotificationMessage struct {
	Title      string
	Status     string // firing / resolved
	Severity   string
	RuleName   string
	Target     string
	Summary    string
	OccurredAt time.Time
}

// Send 向指定渠道发送告警通知（带 3 次退避重试）。
func (n *Notifier) Send(ctx context.Context, ch model.NotificationChannel, msg NotificationMessage) error {
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		err := n.sendOnce(ctx, ch, msg)
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt < 3 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}
	}
	return fmt.Errorf("渠道 %s 推送失败(已重试 3 次): %w", ch.Name, lastErr)
}

// SendTest 向指定渠道发送一条测试通知，用于后台界面一键验证配置。
func (n *Notifier) SendTest(ctx context.Context, ch model.NotificationChannel) error {
	return n.Send(ctx, ch, NotificationMessage{
		Title:      "BMC Monitor v2 告警链路测试",
		Status:     model.AlertStatusFiring,
		Severity:   "info",
		RuleName:   "ManualTest",
		Target:     "control-plane",
		Summary:    "这是一条手动触发的测试通知，收到说明该告警渠道配置正常。",
		OccurredAt: n.nowFn(),
	})
}

func (n *Notifier) sendOnce(ctx context.Context, ch model.NotificationChannel, msg NotificationMessage) error {
	switch ch.Type {
	case model.ChannelDingTalk:
		return n.sendDingTalk(ctx, ch.Config, msg)
	case model.ChannelWeCom:
		return n.sendWeCom(ctx, ch.Config, msg)
	case model.ChannelFeishu:
		return n.sendFeishu(ctx, ch.Config, msg)
	case model.ChannelWebhook:
		return n.sendWebhook(ctx, ch.Config, msg)
	case model.ChannelSMTP:
		return n.sendSMTP(ch.Config, msg)
	default:
		return fmt.Errorf("不支持的通知渠道类型: %s", ch.Type)
	}
}

func (n *Notifier) formatMarkdown(msg NotificationMessage, doubleNewline bool) string {
	head := "🚨 告警触发"
	if msg.Status == model.AlertStatusResolved {
		head = "✅ 告警已恢复"
	}
	ts := msg.OccurredAt
	if ts.IsZero() {
		ts = n.nowFn()
	}
	lines := []string{
		fmt.Sprintf("### %s: %s", head, msg.RuleName),
		fmt.Sprintf("> 状态: %s", msg.Status),
		fmt.Sprintf("> 级别: %s", msg.Severity),
		fmt.Sprintf("> 目标: %s", msg.Target),
		fmt.Sprintf("> 时间: %s", ts.Local().Format("2006-01-02 15:04:05")),
		fmt.Sprintf("> 详情: %s", msg.Summary),
	}
	sep := "\n"
	if doubleNewline {
		sep = "\n\n"
	}
	return strings.Join(lines, sep)
}

// SignDingTalkURL 按钉钉自定义机器人官方规范计算加签 URL：
// string_to_sign = "{timestamp_ms}\n{secret}"，HMAC-SHA256(secret) -> Base64 -> URL Query Escape。
func SignDingTalkURL(rawURL, secret string, now time.Time) string {
	if strings.TrimSpace(secret) == "" {
		return rawURL
	}
	ts := strconv.FormatInt(now.UnixMilli(), 10)
	stringToSign := ts + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(stringToSign))
	sign := url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return fmt.Sprintf("%s%stimestamp=%s&sign=%s", rawURL, sep, ts, sign)
}

func (n *Notifier) sendDingTalk(ctx context.Context, cfg map[string]string, msg NotificationMessage) error {
	webhook := strings.TrimSpace(cfg["webhook_url"])
	if webhook == "" {
		return errors.New("缺少 webhook_url")
	}
	targetURL := SignDingTalkURL(webhook, strings.TrimSpace(cfg["secret"]), n.nowFn())
	text := truncateUTF8Bytes(n.formatMarkdown(msg, true), 15000)
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": nonEmpty(msg.Title, "监控告警"),
			"text":  text,
		},
	}
	return n.postJSONCheckCode(ctx, targetURL, payload, "")
}

func (n *Notifier) sendWeCom(ctx context.Context, cfg map[string]string, msg NotificationMessage) error {
	webhook := strings.TrimSpace(cfg["webhook_url"])
	if webhook == "" {
		return errors.New("缺少 webhook_url")
	}
	// 严格按 UTF-8 字节截断，规避多字节中文超 4096 字节被企微拒收
	content := truncateUTF8Bytes(n.formatMarkdown(msg, false), wecomMaxBytes)
	payload := map[string]any{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": content,
		},
	}
	return n.postJSONCheckCode(ctx, webhook, payload, "")
}

// SignFeishu 按飞书自定义机器人官方规范计算加签（key = "{timestamp_sec}\n{secret}"）。
func SignFeishu(secret string, now time.Time) (timestamp string, sign string) {
	ts := strconv.FormatInt(now.Unix(), 10)
	key := ts + "\n" + secret
	mac := hmac.New(sha256.New, []byte(key))
	return ts, base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (n *Notifier) sendFeishu(ctx context.Context, cfg map[string]string, msg NotificationMessage) error {
	webhook := strings.TrimSpace(cfg["webhook_url"])
	if webhook == "" {
		return errors.New("缺少 webhook_url")
	}
	payload := map[string]any{
		"msg_type": "text",
		"content": map[string]string{
			"text": truncateUTF8Bytes(n.formatMarkdown(msg, false), 15000),
		},
	}
	if secret := strings.TrimSpace(cfg["secret"]); secret != "" {
		ts, sign := SignFeishu(secret, n.nowFn())
		payload["timestamp"] = ts
		payload["sign"] = sign
	}
	return n.postJSONCheckCode(ctx, webhook, payload, "")
}

func (n *Notifier) sendWebhook(ctx context.Context, cfg map[string]string, msg NotificationMessage) error {
	targetURL := strings.TrimSpace(cfg["webhook_url"])
	if targetURL == "" {
		return errors.New("缺少 webhook_url")
	}
	payload := map[string]any{
		"title":       msg.Title,
		"status":      msg.Status,
		"severity":    msg.Severity,
		"rule_name":   msg.RuleName,
		"target":      msg.Target,
		"summary":     msg.Summary,
		"occurred_at": msg.OccurredAt.UTC().Format(time.RFC3339),
	}
	return n.postJSONCheckCode(ctx, targetURL, payload, strings.TrimSpace(cfg["bearer_token"]))
}

func (n *Notifier) sendSMTP(cfg map[string]string, msg NotificationMessage) error {
	host := strings.TrimSpace(cfg["host"])
	port := strings.TrimSpace(cfg["port"])
	if port == "" {
		port = "587"
	}
	from := strings.TrimSpace(cfg["from"])
	toRaw := strings.TrimSpace(cfg["to"])
	if host == "" || from == "" || toRaw == "" {
		return errors.New("SMTP 配置缺少 host / from / to")
	}
	var to []string
	for _, addr := range strings.Split(toRaw, ",") {
		if a := strings.TrimSpace(addr); a != "" {
			to = append(to, a)
		}
	}
	subject := fmt.Sprintf("[%s][%s] %s - %s", strings.ToUpper(msg.Status), msg.Severity, msg.RuleName, msg.Target)
	body := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n",
		from, strings.Join(to, ","), subject, n.formatMarkdown(msg, false))

	var auth smtp.Auth
	if user := strings.TrimSpace(cfg["username"]); user != "" {
		auth = smtp.PlainAuth("", user, cfg["password"], host)
	}
	return smtp.SendMail(host+":"+port, auth, from, to, []byte(body))
}

func (n *Notifier) postJSONCheckCode(ctx context.Context, targetURL string, payload any, bearer string) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := n.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	// 检查钉钉/企微/飞书常见的 JSON 业务错误码（errcode / code）
	var parsed map[string]any
	if json.Unmarshal(body, &parsed) == nil {
		for _, field := range []string{"errcode", "code"} {
			if v, ok := parsed[field]; ok {
				if num, ok := v.(float64); ok && int(num) != 0 {
					return fmt.Errorf("对方返回错误 %s=%d: %s", field, int(num), strings.TrimSpace(string(body)))
				}
			}
		}
	}
	return nil
}

// TruncateUTF8Bytes 严格按 UTF-8 字节数安全截断，绝不把多字节汉字切碎。
func TruncateUTF8Bytes(s string, maxBytes int) string {
	return truncateUTF8Bytes(s, maxBytes)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes <= 0 {
		return s
	}
	suffix := "\n...(已截断)"
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		limit = maxBytes
		suffix = ""
	}
	i := 0
	for i < len(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		if i+size > limit {
			break
		}
		i += size
	}
	return s[:i] + suffix
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
