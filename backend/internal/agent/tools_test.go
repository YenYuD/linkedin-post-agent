package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/YenYuD/linkedin-post-agent/backend/internal/clock"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/post"
	"github.com/YenYuD/linkedin-post-agent/backend/internal/store"
	"github.com/stretchr/testify/require"
)

func js(s string) json.RawMessage { return json.RawMessage(s) }

func newExecutor(t *testing.T) (*ToolExecutor, *post.Repo) {
	t.Helper()
	db := store.OpenTest(t)
	seedSessions(t, db, "s1", "s2")
	repo := post.NewRepo(db, clock.NewFake(T0))
	return NewToolExecutor(repo), repo
}

func mustCreate(t *testing.T, repo *post.Repo, session string) post.Post {
	t.Helper()
	p, err := repo.Create(context.Background(), session, "hello", "zh", nil)
	require.NoError(t, err)
	return p
}

func TestCreateDraftWithCard(t *testing.T) {
	ex, repo := newExecutor(t)
	ctx := context.Background()
	res, isErr := ex.Execute(ctx, "s1", "create_draft", js(`{"content":"Go context","language":"zh",`+
		`"card":{"title":"Go 的 context\n怎麼傳","points":["取消要往下傳","不要存在 struct"],"code":"","tag":"Backend · Go"}}`))
	require.False(t, isErr, res)
	var out struct{ Post post.Post }
	require.NoError(t, json.Unmarshal([]byte(res), &out))
	got, err := repo.Get(ctx, "s1", out.Post.ID)
	require.NoError(t, err)
	require.Equal(t, "Go 的 context\n怎麼傳", got.Card.Title)
	require.Equal(t, "Backend · Go", got.Card.Tag)
}

func TestInvalidCardStillSavesDraft(t *testing.T) {
	ex, repo := newExecutor(t)
	ctx := context.Background()
	res, isErr := ex.Execute(ctx, "s1", "create_draft", js(`{"content":"x","language":"zh",`+
		`"card":{"title":"t","points":["1","2","3","4"],"code":"","tag":"Go"}}`))
	require.False(t, isErr, res)
	require.Contains(t, res, "重點要 2～3 條")
	require.Contains(t, res, "update_draft")
	var out struct{ Post post.Post }
	require.NoError(t, json.Unmarshal([]byte(res), &out))
	got, err := repo.Get(ctx, "s1", out.Post.ID)
	require.NoError(t, err)
	require.Equal(t, "x", got.Content)
	require.Nil(t, got.Card)

	res, isErr = ex.Execute(ctx, "s1", "update_draft", js(`{"post_id":"`+got.ID+`","content":"v2",`+
		`"card":{"title":"","points":["1","2"],"code":"","tag":"Go"}}`))
	require.False(t, isErr, res)
	require.Contains(t, res, "標題要")
	got, err = repo.Get(ctx, "s1", got.ID)
	require.NoError(t, err)
	require.Equal(t, "v2", got.Content)
}

func TestToolSchemasStrict(t *testing.T) {
	for _, name := range []string{"create_draft", "update_draft"} {
		var def ToolDef
		for _, d := range Tools {
			if d.Name == name {
				def = d
			}
		}
		require.Contains(t, def.Schema["required"], "card", name)
		c := def.Schema["properties"].(map[string]any)["card"].(map[string]any)
		require.Equal(t, false, c["additionalProperties"])
		require.ElementsMatch(t, []string{"code", "lang", "points", "tag", "title"}, c["required"])
	}
}

func TestToolDefsAreStrict(t *testing.T) {
	require.Len(t, Tools, 5)
	for _, d := range Tools {
		require.Equal(t, false, d.Schema["additionalProperties"], d.Name)
		props := d.Schema["properties"].(map[string]any)
		require.Len(t, d.Schema["required"], len(props), d.Name)
	}
	require.True(t, RequiresApproval("schedule_post"))
	require.True(t, RequiresApproval("unschedule_post"))
	require.False(t, RequiresApproval("create_draft"))
}

func TestCreateAndUpdateDraft(t *testing.T) {
	ex, _ := newExecutor(t)
	ctx := context.Background()
	res, isErr := ex.Execute(ctx, "s1", "create_draft", js(`{"content":"Go context","language":"zh"}`))
	require.False(t, isErr, res)
	var out struct{ Post post.Post }
	require.NoError(t, json.Unmarshal([]byte(res), &out))
	require.Equal(t, "Go context", out.Post.Content)

	res, isErr = ex.Execute(ctx, "s1", "update_draft", js(`{"post_id":"`+out.Post.ID+`","content":"v2"}`))
	require.False(t, isErr, res)
	require.Contains(t, res, `"content":"v2"`)
}

func TestSchedulePostRejectsMissingOffsetAndPast(t *testing.T) {
	ex, repo := newExecutor(t)
	ctx := context.Background()
	p := mustCreate(t, repo, "s1")
	res, isErr := ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"2026-12-17T09:00:00"}`))
	require.True(t, isErr)
	require.Contains(t, res, "時區")
	res, isErr = ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"2026-12-15T09:00:00+08:00"}`))
	require.True(t, isErr)
	require.Contains(t, res, "過去")
	res, isErr = ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"not a time+08:00"}`))
	require.True(t, isErr)
	require.Contains(t, res, "RFC 3339")
	res, isErr = ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"2026-12-17T09:00:00+08:00"}`))
	require.False(t, isErr, res)
	require.Contains(t, res, `"status":"scheduled"`)

	res, isErr = ex.Execute(ctx, "s1", "unschedule_post", js(`{"post_id":"`+p.ID+`"}`))
	require.False(t, isErr, res)
	require.Contains(t, res, `"status":"draft"`)
	res, isErr = ex.Execute(ctx, "s1", "unschedule_post", js(`{"post_id":"`+p.ID+`"}`))
	require.True(t, isErr)
	require.Contains(t, res, "狀態")
}

func TestToolsAreSessionScoped(t *testing.T) {
	ex, repo := newExecutor(t)
	p := mustCreate(t, repo, "s1")
	res, isErr := ex.Execute(context.Background(), "s2", "update_draft", js(`{"post_id":"`+p.ID+`","content":"x"}`))
	require.True(t, isErr)
	require.Contains(t, res, "找不到")
}

func TestCreateDraftTooLong(t *testing.T) {
	ex, _ := newExecutor(t)
	in, _ := json.Marshal(map[string]string{"content": strings.Repeat("字", 3001), "language": "zh"})
	res, isErr := ex.Execute(context.Background(), "s1", "create_draft", in)
	require.True(t, isErr)
	require.Contains(t, res, "3000")
}

func TestUnknownToolAndBadJSON(t *testing.T) {
	ex, _ := newExecutor(t)
	ctx := context.Background()
	res, isErr := ex.Execute(ctx, "s1", "delete_everything", js(`{}`))
	require.True(t, isErr)
	require.Contains(t, res, "delete_everything")
	res, isErr = ex.Execute(ctx, "s1", "create_draft", js(`{not json`))
	require.True(t, isErr)
	require.NotEmpty(t, res)
	_, isErr = ex.Execute(ctx, "s1", "list_posts", js(`{"status":"bogus"}`))
	require.True(t, isErr)
}

func TestListPostsFilter(t *testing.T) {
	ex, repo := newExecutor(t)
	ctx := context.Background()
	mustCreate(t, repo, "s1")
	p := mustCreate(t, repo, "s1")
	_, err := repo.Schedule(ctx, "s1", p.ID, T0.Add(3600e9))
	require.NoError(t, err)

	var out struct{ Posts []post.Post }
	res, isErr := ex.Execute(ctx, "s1", "list_posts", js(`{"status":"all"}`))
	require.False(t, isErr)
	require.NoError(t, json.Unmarshal([]byte(res), &out))
	require.Len(t, out.Posts, 2)
	res, isErr = ex.Execute(ctx, "s1", "list_posts", js(`{"status":"draft"}`))
	require.False(t, isErr)
	require.NoError(t, json.Unmarshal([]byte(res), &out))
	require.Len(t, out.Posts, 1)
}
