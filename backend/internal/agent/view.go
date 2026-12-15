package agent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/auth"
)

type View struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Items  []Item `json:"items"`
	Notice string `json:"notice,omitempty"`
}

type Item struct {
	Kind   string      `json:"kind"` // user | assistant | tool | approval
	Text   string      `json:"text,omitempty"`
	Tool   string      `json:"tool,omitempty"`
	PostID string      `json:"post_id,omitempty"`
	Action *ActionView `json:"action,omitempty"`
}

type ActionView struct {
	ID           string     `json:"id"`
	Tool         string     `json:"tool"`
	Status       string     `json:"status"`
	RejectReason string     `json:"reject_reason,omitempty"`
	PostContent  string     `json:"post_content"`
	PublishAt    *time.Time `json:"publish_at,omitempty"`
}

var toolSummaries = map[string]string{
	"create_draft": "已建立草稿",
	"update_draft": "已修改草稿",
	"list_posts":   "查看了貼文列表",
}

type viewMsg struct {
	Role       string       `json:"role"`
	Content    *string      `json:"content"`
	ToolCalls  []oaToolCall `json:"tool_calls"`
	ToolCallID string       `json:"tool_call_id"`
}

func (a *Agent) View(ctx context.Context, s auth.Session, convID string) (View, error) {
	c, err := a.convs.Get(ctx, s.Principal, convID)
	if err != nil {
		return View{}, err
	}
	acts, err := a.convs.ActionsFor(ctx, c.ID)
	if err != nil {
		return View{}, err
	}
	byToolUse := map[string]Action{}
	for _, o := range acts {
		byToolUse[o.ToolUseID] = o
	}

	msgs := make([]viewMsg, 0, len(c.Messages))
	results := map[string]string{}
	for _, raw := range c.Messages {
		var m viewMsg
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		if m.Role == "tool" && m.Content != nil {
			results[m.ToolCallID] = *m.Content
		}
		msgs = append(msgs, m)
	}
	for _, raw := range c.PendingResults {
		var pr pendingResult
		if json.Unmarshal(raw, &pr) == nil && !pr.Pending {
			results[pr.ToolUseID] = pr.Content
		}
	}

	v := View{ID: c.ID, Status: c.Status, Items: []Item{}}
	for _, m := range msgs {
		switch m.Role {
		case "user":
			if m.Content != nil {
				v.Items = append(v.Items, Item{Kind: "user", Text: *m.Content})
			}
		case "assistant":
			if m.Content != nil && strings.TrimSpace(*m.Content) != "" {
				v.Items = append(v.Items, Item{Kind: "assistant", Text: *m.Content})
			}
			for _, tc := range m.ToolCalls {
				v.Items = append(v.Items, a.toolItem(ctx, s, tc, results, byToolUse))
			}
		}
	}
	return v, nil
}

func (a *Agent) toolItem(ctx context.Context, s auth.Session, tc oaToolCall, results map[string]string, acts map[string]Action) Item {
	name := tc.Function.Name
	var in struct {
		PostID    string `json:"post_id"`
		PublishAt string `json:"publish_at"`
	}
	json.Unmarshal([]byte(tc.Function.Arguments), &in)

	if RequiresApproval(name) {
		it := Item{Kind: "approval", Tool: name, PostID: in.PostID}
		av := &ActionView{Tool: name, Status: ActionPending}
		if o, ok := acts[tc.ID]; ok {
			av.ID, av.Status, av.RejectReason = o.ID, o.Status, o.RejectReason
		}
		if p, err := a.posts.Get(ctx, s.Principal, in.PostID); err == nil {
			av.PostContent = p.Content
		}
		if t, err := time.Parse(time.RFC3339, in.PublishAt); err == nil {
			av.PublishAt = &t
		}
		it.Action = av
		return it
	}

	text, ok := toolSummaries[name]
	if !ok {
		text = "使用了 " + name
	}
	res := results[tc.ID]
	if strings.HasPrefix(res, "錯誤：") || (res != "" && !strings.HasPrefix(res, "{")) {
		text += "（失敗）"
	}
	it := Item{Kind: "tool", Tool: name, Text: text}
	var out struct {
		Post struct {
			ID string `json:"id"`
		} `json:"post"`
	}
	if json.Unmarshal([]byte(res), &out) == nil {
		it.PostID = out.Post.ID
	}
	return it
}
