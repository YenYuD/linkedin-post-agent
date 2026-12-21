package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/card"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
)

func obj(props map[string]any) map[string]any {
	required := make([]string, 0, len(props))
	for k := range props {
		required = append(required, k)
	}
	sort.Strings(required)
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var str = map[string]any{"type": "string"}

var cardSchema = func() map[string]any {
	c := obj(map[string]any{
		"title": map[string]any{"type": "string", "description": "卡片標題，最多 30 字。超過 12 字時用一個 \\n 斷在語意完整的地方（不要把詞拆開）"},
		"points": map[string]any{"type": "array", "items": str,
			"description": "2～3 條重點，每條最多 25 字，短句、不要句號"},
		"code": map[string]any{"type": "string",
			"description": "一小段最能代表主題的程式碼，最多 8 行、每行 70 字元；沒有適合的就給空字串"},
		"tag":  map[string]any{"type": "string", "description": "技術領域標籤，最多 24 字，例如 Backend · Go、Frontend · React"},
		"lang": map[string]any{"type": "string", "description": "code 的程式語言，用來上色，例如 go、typescript、tsx、sql、bash；沒有程式碼就給空字串"},
	})
	c["description"] = "配圖卡片的內容，會排進 1200×1200 的圖片"
	return c
}()

var Tools = []ToolDef{
	{
		Name:        "create_draft",
		Description: "把寫好的貼文存成新草稿，並附上配圖卡片內容。content 是完整貼文內容（最多 3000 字），language 是 zh 或 en。",
		Schema: obj(map[string]any{
			"content":  map[string]any{"type": "string", "description": "完整貼文內容"},
			"language": map[string]any{"type": "string", "enum": []string{"zh", "en"}},
			"card":     cardSchema,
		}),
	},
	{
		Name:        "update_draft",
		Description: "用新內容取代某篇貼文的內容，配圖卡片也跟著新內容更新。只能改草稿或已排程的貼文。",
		Schema: obj(map[string]any{"post_id": str, "content": map[string]any{"type": "string", "description": "修改後的完整貼文內容"},
			"card": cardSchema}),
	},
	{
		Name:        "list_posts",
		Description: "列出使用者的貼文。status 用 all 代表全部。",
		Schema: obj(map[string]any{"status": map[string]any{"type": "string",
			"enum": []string{"all", "draft", "scheduled", "notifying", "notified", "posted", "failed"}}}),
	},
	{
		Name:        "schedule_post",
		Description: "排程在指定時間提醒使用者發文（不會自動發出）。publish_at 是 RFC 3339 並帶時區，例如 2026-12-17T09:00:00+08:00。需要使用者同意才會執行。",
		Schema:      obj(map[string]any{"post_id": str, "publish_at": str}),
	},
	{
		Name:        "unschedule_post",
		Description: "取消某篇貼文的排程，讓它回到草稿。需要使用者同意才會執行。",
		Schema:      obj(map[string]any{"post_id": str}),
	},
}

func RequiresApproval(name string) bool {
	return name == "schedule_post" || name == "unschedule_post"
}

type ToolExecutor struct {
	posts *post.Repo
}

func NewToolExecutor(posts *post.Repo) *ToolExecutor {
	return &ToolExecutor{posts: posts}
}

var tzSuffix = regexp.MustCompile(`(Z|[+-]\d{2}:\d{2})$`)

// Execute never returns a Go error: failures go back to the model as a tool error
// it can read and fix.
func (ex *ToolExecutor) Execute(ctx context.Context, sessionID, name string, input json.RawMessage) (string, bool) {
	var in struct {
		PostID    string     `json:"post_id"`
		Content   string     `json:"content"`
		Language  string     `json:"language"`
		Status    string     `json:"status"`
		PublishAt string     `json:"publish_at"`
		Card      *card.Card `json:"card"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "參數不是合法的 JSON：" + err.Error(), true
	}

	var p post.Post
	var err error
	cardErr := ""
	switch name {
	case "create_draft":
		p, err = ex.posts.Create(ctx, sessionID, in.Content, in.Language, in.Card)
		if errors.Is(err, post.ErrBadCard) {
			// A bad card must not cost the user their draft: save it without one.
			cardErr = describe(err)
			p, err = ex.posts.Create(ctx, sessionID, in.Content, in.Language, nil)
		}
	case "update_draft":
		p, err = ex.posts.UpdateContent(ctx, sessionID, in.PostID, in.Content, in.Card)
		if errors.Is(err, post.ErrBadCard) {
			cardErr = describe(err)
			p, err = ex.posts.UpdateContent(ctx, sessionID, in.PostID, in.Content, nil)
		}
	case "list_posts":
		return ex.list(ctx, sessionID, in.Status)
	case "schedule_post":
		if !tzSuffix.MatchString(in.PublishAt) {
			return "時間要帶時區，例如 2026-12-17T09:00:00+08:00", true
		}
		at, perr := time.Parse(time.RFC3339, in.PublishAt)
		if perr != nil {
			return "時間格式要是 RFC 3339，例如 2026-12-17T09:00:00+08:00", true
		}
		p, err = ex.posts.Schedule(ctx, sessionID, in.PostID, at)
	case "unschedule_post":
		p, err = ex.posts.Unschedule(ctx, sessionID, in.PostID)
	default:
		return fmt.Sprintf("沒有 %s 這個工具", name), true
	}
	if err != nil {
		return describe(err), true
	}
	if cardErr != "" {
		return string(mustJSON(map[string]any{"post": p,
			"card_error": "貼文已存好，但" + cardErr + "。請用 update_draft 帶修正後的 card 再存一次"})), false
	}
	return string(mustJSON(map[string]any{"post": p})), false
}

func (ex *ToolExecutor) list(ctx context.Context, sessionID, status string) (string, bool) {
	filter := post.Status(status)
	switch status {
	case "all":
		filter = ""
	case "draft", "scheduled", "notifying", "notified", "posted", "failed":
	default:
		return "status 只能是 all、draft、scheduled、notifying、notified、posted、failed", true
	}
	posts, err := ex.posts.List(ctx, sessionID, filter)
	if err != nil {
		return describe(err), true
	}
	return string(mustJSON(map[string]any{"posts": posts})), false
}

func describe(err error) string {
	switch {
	case errors.Is(err, post.ErrNotFound):
		return "找不到這篇貼文，請先用 list_posts 確認 post_id"
	case errors.Is(err, post.ErrPastTime):
		return "這個時間已經過去了，請選未來的時間"
	case errors.Is(err, post.ErrTooLong):
		return fmt.Sprintf("內容太長，LinkedIn 貼文最多 %d 字", post.MaxContentRunes)
	case errors.Is(err, post.ErrEmpty):
		return "內容不能是空的"
	case errors.Is(err, post.ErrBadLanguage):
		return "language 只能是 zh 或 en"
	case errors.Is(err, post.ErrInvalidTransition):
		return "這篇貼文目前的狀態不能做這個動作，請先用 list_posts 查看狀態"
	case errors.Is(err, post.ErrBadCard):
		return "配圖卡片內容不符合限制，" + strings.TrimPrefix(err.Error(), post.ErrBadCard.Error()+": "+card.ErrInvalid.Error()+": ")
	case errors.Is(err, post.ErrConflict):
		return "這篇貼文剛剛被改過了，請先用 list_posts 查看最新狀態"
	default:
		return "系統錯誤，請稍後再試"
	}
}
