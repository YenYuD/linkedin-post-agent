package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/scheduler"
)

const defaultBaseURL = "https://api.resend.com"

// Email sends reminders through Resend.
type Email struct {
	APIKey     string
	From       string
	To         string
	AppBaseURL string
	BaseURL    string
	HTTP       *http.Client
	// CardURL returns a download link for the post's card image, or "" for none.
	// It must return the same link on every retry of one reminder (idempotency key).
	CardURL func(post.Post) string
}

var htmlTmpl = template.Must(template.New("mail").Parse(`<!doctype html>
<html><body style="font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;color:#1f2328;max-width:560px;margin:0 auto;padding:24px">
<p style="font-size:16px">你排程的貼文到時間了：</p>
<div style="white-space:pre-wrap;border:1px solid #d0d7de;border-radius:8px;padding:16px;font-size:15px;line-height:1.6">{{.Content}}</div>
<p style="margin:24px 0">
<a href="{{.ShareURL}}" style="background:#0a66c2;color:#fff;padding:10px 18px;border-radius:20px;text-decoration:none;font-weight:600">在 LinkedIn 開啟</a>
</p>
{{if .CardURL}}<p style="font-size:14px">配圖：<a href="{{.CardURL}}">下載配圖</a>（發文時自己把圖片加進去）</p>
{{end}}<p style="font-size:13px;color:#57606a">發出之後，記得回 <a href="{{.AppURL}}">LinkedIn 發文助理</a> 按「我已發出」。</p>
</body></html>`))

type mailData struct {
	Content  string
	ShareURL template.URL
	AppURL   template.URL
	CardURL  string
}

func (e *Email) Notify(ctx context.Context, p post.Post) error {
	share := ShareURL(p.Content)
	cardURL := ""
	if e.CardURL != nil {
		cardURL = e.CardURL(p)
	}
	var h bytes.Buffer
	if err := htmlTmpl.Execute(&h, mailData{Content: p.Content, ShareURL: template.URL(share),
		AppURL: template.URL(e.AppBaseURL), CardURL: cardURL}); err != nil {
		return err
	}
	lines := []string{
		"你排程的貼文到時間了：",
		"",
		p.Content,
		"",
		"在 LinkedIn 開啟：" + share,
	}
	if cardURL != "" {
		lines = append(lines, "下載配圖："+cardURL)
	}
	lines = append(lines, "", "發出之後，記得回 LinkedIn 發文助理按「我已發出」："+e.AppBaseURL)
	text := strings.Join(lines, "\n")

	body, err := json.Marshal(map[string]any{
		"from":    e.From,
		"to":      []string{e.To},
		"subject": Subject(p.Content),
		"html":    h.String(),
		"text":    text,
	})
	if err != nil {
		return err
	}

	base := e.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/emails", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+e.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey(p))

	client := e.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return scheduler.Retryable(fmt.Errorf("resend request: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 {
		return nil
	}
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	err = fmt.Errorf("resend %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	switch {
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode == http.StatusConflict, resp.StatusCode >= 500:
		return scheduler.Retryable(err)
	default:
		return err
	}
}

// idempotencyKey is stable per post and scheduled time, so a retry never sends twice
// but rescheduling the same post sends a new reminder.
func idempotencyKey(p post.Post) string {
	var at int64
	if p.PublishAt != nil {
		at = p.PublishAt.Unix()
	}
	return fmt.Sprintf("post-%s-%d", p.ID, at)
}
