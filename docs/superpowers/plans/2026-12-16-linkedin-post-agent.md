# LinkedIn 發文 agent 實作計畫

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 做出一個聊天式 agent：幫使用者把技術主題寫成 LinkedIn 貼文草稿，經使用者同意後排程，時間到用 email（擁有者）或 app 內通知（訪客）提醒發文。

**Architecture:** 一個 Go 執行檔同時提供 React 靜態檔（`embed`）、HTTP API、agent 迴圈和排程 worker，資料存 PostgreSQL。agent 是自己寫的 Claude 工具呼叫迴圈，遇到需要同意的工具就把對話存進資料庫並停下，等使用者按同意後接著跑。開發時 Vite 的 proxy 把 `/api` 轉給 Go。

**Tech Stack:** Go 1.27、PostgreSQL 17（`database/sql`＋`github.com/jackc/pgx/v5/stdlib`）、`github.com/anthropics/anthropic-sdk-go/v2`、Resend REST API；React＋Vite（TypeScript、Tailwind、React Router、TanStack Query）；Railway、GitHub Actions。

**Spec:** `docs/superpowers/specs/2026-12-15-linkedin-post-agent-design.md`

## Global Constraints

- 後端在 `backend/`（Go module `github.com/YenYuD/linkedin-post-agent/backend`），前端在 `frontend/`；前端 build 輸出到 `backend/internal/web/dist`。
- 時間欄位用 `timestamptz`；Go 寫入前一律 `.UTC().Truncate(time.Microsecond)`（Postgres 精度）；JSON 一律 RFC 3339；「今天」的計算與前端顯示用 `Asia/Taipei`。
- 本機資料庫：開發 `postgres://localhost:5432/linkedin_post_agent?sslmode=disable`，測試 `postgres://localhost:5432/linkedin_post_agent_test?sslmode=disable`（已建好；`psql` 在 `/opt/homebrew/opt/postgresql@17/bin`）。
- 模型 `claude-opus-5-5`，thinking `{type: "adaptive"}`，`effort: "low"`，`max_tokens: 16000`，beta `server-side-fallback-2026-07-01` 加 `fallbacks: "default"`。
- 貼文狀態只有：`draft`、`scheduled`、`notifying`、`notified`、`posted`、`failed`。
- 提醒最多嘗試 4 次，失敗後等待 30 秒、2 分、8 分；第 4 次失敗標記 `failed`。
- 排程時間不得早於現在減 1 分鐘。貼文內容上限 3000 字元（以 rune 計，LinkedIn 的上限）。
- 訪客：每 session 每天 20 回合；全站每天 300 回合（`GLOBAL_DAILY_LIMIT`）；訪客 session 24 小時過期並連同資料刪除。擁有者 session 30 天，不受額度限制。
- 登入失敗限速：同一 IP 每分鐘 5 次。
- 單一回合最多 10 次 Claude 呼叫。
- `notifying` 且 `claimed_at` 超過 2 分鐘 → 啟動時改 `failed`，不自動重寄。
- 錯誤 JSON 格式：`{"error": {"code": "...", "message": "..."}}`。
- 程式碼不留票號或長註解；git 的 `add` 和 `commit` 要分成兩個指令下（本機有 hook 會擋）。commit 作者是 repo 的 local config（YenYuD），不要改。
- 不串 LinkedIn API、不實作 LinkedIn Publisher。

## Review Focus

1. **agent 給了沒有時區或已過去的排程時間**（例如 `2026-12-17T09:00:00`、昨天）：工具要回 `is_error` 讓 Claude 改正，不能當成 UTC 排下去，也不能讓整個回合失敗。→ Task 8 測試 `TestSchedulePostRejectsMissingOffsetAndPast`。
2. **同一張確認卡被連按兩次同意**（或兩個分頁同時按）：只能執行一次。→ Task 9 測試 `TestDecideTwiceReturnsAlreadyDecided`。
3. **確認卡還沒按，使用者先在貼文列表把那篇刪掉或自己排程了**：按同意後工具回 `is_error`，agent 正常說明，不能 500。→ Task 9 測試 `TestApproveAfterPostChangedReturnsToolError`。
4. **訪客拿別人的貼文、對話、確認卡 id 來打 API**：一律 404，看不出是否存在。→ Task 10 測試 `TestCrossSessionAccessIs404`。
5. **貼文含中文、emoji、換行、`&`、`#`**：email 主旨依 rune 截斷不出亂碼，LinkedIn 預填網址正確編碼。→ Task 6 測試 `TestSubjectTruncatesByRune`、`TestShareURLEncodes`。

---

## 檔案結構

```
backend/
  go.mod
  cmd/server/main.go              組裝與啟動（HTTP、worker、清理）
  internal/config/config.go       讀環境變數
  internal/clock/clock.go         Clock 介面、Real、Fake
  internal/id/id.go               隨機 id
  internal/store/store.go         連 Postgres、套 schema、測試用獨立 schema
  internal/store/schema.sql       全部資料表
  internal/post/status.go         狀態機
  internal/post/repo.go           貼文存取（含 worker 用的方法）
  internal/scheduler/worker.go    排程 worker、Notifier、退避
  internal/notify/email.go        Resend 寄信
  internal/notify/share.go        LinkedIn 預填網址、主旨
  internal/auth/session.go        session 存取、cookie 簽章、middleware
  internal/auth/ratelimit.go      登入限速
  internal/usage/usage.go         每日額度
  internal/agent/llm.go           LLM 介面與 Claude 實作
  internal/agent/conversation.go  對話與確認卡的存取
  internal/agent/tools.go         工具定義與執行
  internal/agent/agent.go         回合迴圈、同意／拒絕
  internal/agent/view.go          轉成前端顯示用格式
  internal/agent/prompt.go        system prompt
  internal/httpapi/server.go      路由、錯誤格式
  internal/httpapi/*_handlers.go  各組 handler
  internal/web/web.go             embed 前端、SPA fallback
  internal/web/dist/.gitkeep      前端 build 產物放這裡（不進版控，只留 .gitkeep）
frontend/                         React＋Vite
Dockerfile, railway.json, .github/workflows/ci.yml, README.md
```

每個 package 的測試檔放在同目錄 `*_test.go`。

---

### Task 1: Go 骨架、設定、時鐘、id、資料庫（Postgres）

**Files:**
- Create: `backend/go.mod`、`backend/cmd/server/main.go`、`backend/internal/config/config.go`、`backend/internal/clock/clock.go`、`backend/internal/id/id.go`、`backend/internal/store/store.go`、`backend/internal/store/schema.sql`
- Test: `backend/internal/config/config_test.go`、`backend/internal/store/store_test.go`、`backend/internal/clock/clock_test.go`

**Interfaces:**
- Produces:
  - `config.Load() (config.Config, error)`；`Config{Addr, DatabaseURL, AnthropicAPIKey, OwnerPassword, SessionSecret, ResendAPIKey, OwnerEmail, MailFrom, AppBaseURL string; GlobalDailyLimit, GuestDailyLimit int; CookieSecure bool}`
  - `clock.Clock interface{ Now() time.Time }`、`clock.Real{}`、`clock.NewFake(t time.Time) *clock.Fake`（`Now`、`Advance(d time.Duration)`、`Set(t)`，需併發安全）
  - `id.New() string`（16 bytes `crypto/rand`，hex）
  - `store.Open(ctx context.Context, url string) (*sql.DB, error)`：連線、`Ping`、套 schema
  - `store.ApplySchema(ctx context.Context, db *sql.DB) error`
  - `store.OpenTest(t testing.TB) *sql.DB`：連 `TEST_DATABASE_URL`（預設本機測試庫），建立隨機名稱的 schema（`t_` + id），用 `search_path=<schema>` 再開一個連線並套 schema，`t.Cleanup` 時 `DROP SCHEMA ... CASCADE`。這樣 `go test ./...` 多個 package 平行跑也不會互相干擾

- [ ] **Step 1: 初始化 module 與相依**

```bash
cd backend
go mod init github.com/YenYuD/linkedin-post-agent/backend
go get github.com/jackc/pgx/v5
```

- [ ] **Step 2: 寫 config 的失敗測試**

```go
func TestLoadRequiresSecrets(t *testing.T) {
    t.Setenv("OWNER_PASSWORD", "")
    t.Setenv("SESSION_SECRET", "x")
    t.Setenv("ANTHROPIC_API_KEY", "k")
    _, err := config.Load()
    require.ErrorContains(t, err, "OWNER_PASSWORD")
}

func TestLoadDefaults(t *testing.T) {
    t.Setenv("OWNER_PASSWORD", "p"); t.Setenv("SESSION_SECRET", "s"); t.Setenv("ANTHROPIC_API_KEY", "k")
    c, err := config.Load()
    require.NoError(t, err)
    require.Equal(t, ":8080", c.Addr)
    require.Equal(t, "postgres://localhost:5432/linkedin_post_agent?sslmode=disable", c.DatabaseURL)
    require.Equal(t, 300, c.GlobalDailyLimit)
    require.Equal(t, 20, c.GuestDailyLimit)
    require.True(t, c.CookieSecure)
}
```

（測試用 `github.com/stretchr/testify/require`，`go get` 進來。）

- [ ] **Step 3: 執行，確認失敗**

Run: `cd backend && go test ./internal/config/`
Expected: FAIL（`config.Load` 未定義）

- [ ] **Step 4: 實作 `config.Load`**

環境變數對應：`ADDR`(預設 `:8080`；有 `PORT` 時用 `:`+PORT，Railway 會給)、`DATABASE_URL`(預設本機開發庫)、`ANTHROPIC_API_KEY`(必填)、`OWNER_PASSWORD`(必填)、`SESSION_SECRET`(必填)、`RESEND_API_KEY`、`OWNER_EMAIL`、`MAIL_FROM`(預設 `onboarding@resend.dev`)、`APP_BASE_URL`(預設 `http://localhost:3000`)、`GLOBAL_DAILY_LIMIT`(300)、`GUEST_DAILY_LIMIT`(20)、`COOKIE_SECURE`(預設 true，值為 `false` 才關)。缺必填時錯誤訊息列出變數名。

- [ ] **Step 5: 寫 clock 與 store 的測試**

```go
func TestFakeAdvance(t *testing.T) {
    f := clock.NewFake(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC))
    f.Advance(90 * time.Second)
    require.Equal(t, time.Date(2026, 12, 16, 0, 1, 30, 0, time.UTC), f.Now())
}

func TestOpenAppliesSchemaIdempotently(t *testing.T) {
    db := store.OpenTest(t)
    require.NoError(t, store.ApplySchema(context.Background(), db)) // 再套一次不報錯
    for _, tbl := range []string{"sessions", "posts", "conversations", "pending_actions", "usage_counters"} {
        var n int
        require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = $1`, tbl).Scan(&n))
        require.Equal(t, 1, n, tbl)
    }
}

func TestForeignKeyCascade(t *testing.T) {
    db := store.OpenTest(t)
    mustExec(t, db, `INSERT INTO sessions(id, role, created_at, expires_at) VALUES ('s1','guest',now(),now())`)
    mustExec(t, db, `INSERT INTO posts(id, session_id, content, language, status, created_at, updated_at) VALUES ('p1','s1','x','zh','draft',now(),now())`)
    mustExec(t, db, `DELETE FROM sessions WHERE id='s1'`)
    var n int
    require.NoError(t, db.QueryRow(`SELECT count(*) FROM posts`).Scan(&n))
    require.Equal(t, 0, n)
}
```

- [ ] **Step 6: 執行，確認失敗**

Run: `cd backend && go test ./internal/clock/ ./internal/store/`
Expected: FAIL（未定義）

- [ ] **Step 7: 實作 clock、id、store 與 schema**

`store.Open`：`sql.Open("pgx", url)`，`SetMaxOpenConns(10)`，`PingContext`，再 `ApplySchema`。`ApplySchema` 用 `//go:embed schema.sql` 執行整份 SQL。

`schema.sql`（全部 `IF NOT EXISTS`；對話與工具輸入存 `TEXT` 而不是 `jsonb`，因為 `jsonb` 會重排欄位，而 thinking 區塊要原樣送回 Claude）：

```sql
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY, role TEXT NOT NULL CHECK (role IN ('owner','guest')),
  created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS posts (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  content TEXT NOT NULL, language TEXT NOT NULL CHECK (language IN ('zh','en')),
  status TEXT NOT NULL CHECK (status IN ('draft','scheduled','notifying','notified','posted','failed')),
  publish_at timestamptz, attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at timestamptz, claimed_at timestamptz, last_error TEXT NOT NULL DEFAULT '',
  notified_at timestamptz, posted_at timestamptz,
  created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS posts_due ON posts(status, publish_at);
CREATE INDEX IF NOT EXISTS posts_session ON posts(session_id, updated_at);
CREATE TABLE IF NOT EXISTS conversations (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
  messages_json TEXT NOT NULL DEFAULT '[]',
  pending_results_json TEXT NOT NULL DEFAULT '[]',
  status TEXT NOT NULL CHECK (status IN ('idle','running','awaiting_approval')),
  created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS pending_actions (
  id TEXT PRIMARY KEY,
  conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  tool_use_id TEXT NOT NULL, tool_name TEXT NOT NULL, input_json TEXT NOT NULL,
  seq INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending','approved','rejected')),
  reject_reason TEXT NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL, decided_at timestamptz);
CREATE TABLE IF NOT EXISTS usage_counters (
  scope TEXT NOT NULL, day DATE NOT NULL, count INTEGER NOT NULL,
  PRIMARY KEY (scope, day));
```

`main.go` 這一步只做：`config.Load` → `store.Open(ctx, cfg.DatabaseURL)` → `http.ServeMux` 掛 `GET /healthz` 回 `{"ok":true}` → `ListenAndServe`，收到 SIGINT/SIGTERM 時 `Shutdown`。

- [ ] **Step 8: 執行，確認通過**

Run: `cd backend && go vet ./... && go test ./...`
Expected: PASS

- [ ] **Step 9: Commit**

```bash
git add backend
git commit -m "feat(backend): Go 骨架、設定、PostgreSQL schema"
```

---

### Task 2: 貼文狀態機

**Files:**
- Create: `backend/internal/post/status.go`
- Test: `backend/internal/post/status_test.go`

**Interfaces:**
- Produces:
  - `type Status string`；常數 `Draft, Scheduled, Notifying, Notified, Posted, Failed`
  - `type Event string`；常數 `EvSchedule, EvUnschedule, EvEdit, EvClaim, EvNotifyOK, EvRetryLater, EvFail, EvManualRetry, EvMarkPosted, EvDelete`
  - `func Next(from Status, ev Event) (Status, error)`；不合法時回 `ErrInvalidTransition`（`errors.Is` 可判斷）
  - `EvDelete` 合法時回傳 `""`（代表刪除）

- [ ] **Step 1: 寫表格測試**

```go
func TestNext(t *testing.T) {
    ok := []struct{ from Status; ev Event; to Status }{
        {Draft, EvSchedule, Scheduled},
        {Draft, EvEdit, Draft},
        {Draft, EvDelete, ""},
        {Scheduled, EvUnschedule, Draft},
        {Scheduled, EvEdit, Scheduled},
        {Scheduled, EvSchedule, Scheduled},   // 改時間
        {Scheduled, EvClaim, Notifying},
        {Notifying, EvNotifyOK, Notified},
        {Notifying, EvRetryLater, Scheduled},
        {Notifying, EvFail, Failed},
        {Failed, EvManualRetry, Scheduled},
        {Notified, EvMarkPosted, Posted},
    }
    for _, c := range ok {
        got, err := Next(c.from, c.ev)
        require.NoError(t, err, "%s+%s", c.from, c.ev)
        require.Equal(t, c.to, got)
    }
    allStatuses := []Status{Draft, Scheduled, Notifying, Notified, Posted, Failed}
    allEvents := []Event{EvSchedule, EvUnschedule, EvEdit, EvClaim, EvNotifyOK, EvRetryLater, EvFail, EvManualRetry, EvMarkPosted, EvDelete}
    allowed := map[[2]string]bool{}
    for _, c := range ok { allowed[[2]string{string(c.from), string(c.ev)}] = true }
    for _, s := range allStatuses {
        for _, e := range allEvents {
            if allowed[[2]string{string(s), string(e)}] { continue }
            _, err := Next(s, e)
            require.ErrorIs(t, err, ErrInvalidTransition, "%s+%s", s, e)
        }
    }
}
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/post/`
Expected: FAIL（未定義）

- [ ] **Step 3: 實作 `Next`**（用一個 `map[Status]map[Event]Status` 表）

- [ ] **Step 4: 執行，確認通過**

Run: `cd backend && go test ./internal/post/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add backend/internal/post
git commit -m "feat(backend): 貼文狀態機"
```

---

### Task 3: 貼文 repository

**Files:**
- Create: `backend/internal/post/repo.go`
- Test: `backend/internal/post/repo_test.go`

**Interfaces:**
- Consumes: `store.OpenTest`、`clock.Clock`、`id.New`、Task 2 的 `Next`
- Produces:
  - `type Post struct{ ID, SessionID, Content, Language string; Status Status; PublishAt, NextAttemptAt, ClaimedAt, NotifiedAt, PostedAt *time.Time; Attempts int; LastError string; CreatedAt, UpdatedAt time.Time }`（JSON tag 用 snake_case；`SessionID`、`NextAttemptAt`、`ClaimedAt` 加 `json:"-"`）
  - 錯誤：`ErrNotFound`、`ErrPastTime`、`ErrTooLong`、`ErrConflict`、`ErrInvalidTransition`
  - `const MaxContentRunes = 3000`
  - `NewRepo(db *sql.DB, clk clock.Clock) *Repo`
  - 使用者端（全部帶 `sessionID`，不是自己的回 `ErrNotFound`）：
    `Create(ctx, sessionID, content, language string) (Post, error)`、
    `Get(ctx, sessionID, id string) (Post, error)`、
    `List(ctx, sessionID string, status Status) ([]Post, error)`（`status == ""` 代表全部；依 `updated_at` 新到舊）、
    `UpdateContent(ctx, sessionID, id, content string) (Post, error)`、
    `Schedule(ctx, sessionID, id string, at time.Time) (Post, error)`、
    `Unschedule(ctx, sessionID, id string) (Post, error)`、
    `Retry(ctx, sessionID, id string) (Post, error)`、
    `MarkPosted(ctx, sessionID, id string) (Post, error)`、
    `Delete(ctx, sessionID, id string) error`
  - worker 端：
    `ClaimDue(ctx) (*Post, error)`（沒有到期的回 `nil, nil`）、
    `MarkNotified(ctx, id string) error`、
    `MarkRetry(ctx, id string, attempts int, nextAt time.Time, errMsg string) error`、
    `MarkFailed(ctx, id string, attempts int, errMsg string) error`、
    `RecoverStale(ctx, olderThan time.Duration) (int, error)`

- [ ] **Step 1: 寫測試**

每個測試開頭：`db := store.OpenTest(t)`、插入 session `s1`、`s2`（寫一個 test helper `seedSession(t, db, id, role)`），`clk := clock.NewFake(T0)`，`T0 = 2026-12-16T01:00:00Z`。

```go
func TestCreateValidates(t *testing.T) {
    _, err := r.Create(ctx, "s1", strings.Repeat("字", 3001), "zh")
    require.ErrorIs(t, err, ErrTooLong)
    p, err := r.Create(ctx, "s1", strings.Repeat("字", 3000), "zh")
    require.NoError(t, err)
    require.Equal(t, Draft, p.Status)
}

func TestScheduleRejectsPast(t *testing.T) {
    p := mustCreate(t, r, "s1")
    _, err := r.Schedule(ctx, "s1", p.ID, T0.Add(-61*time.Second))
    require.ErrorIs(t, err, ErrPastTime)
    got, err := r.Schedule(ctx, "s1", p.ID, T0.Add(-59*time.Second))
    require.NoError(t, err)
    require.Equal(t, Scheduled, got.Status)
}

func TestOtherSessionIsNotFound(t *testing.T) {
    p := mustCreate(t, r, "s1")
    _, err := r.Get(ctx, "s2", p.ID)
    require.ErrorIs(t, err, ErrNotFound)
    _, err = r.Schedule(ctx, "s2", p.ID, T0.Add(time.Hour))
    require.ErrorIs(t, err, ErrNotFound)
    require.ErrorIs(t, r.Delete(ctx, "s2", p.ID), ErrNotFound)
}

func TestRescheduleResetsRetryState(t *testing.T) {
    // 排程 → 以 SQL 直接設 attempts=2、last_error='x'、next_attempt_at → 再 Schedule 新時間
    // 期望 attempts==0、LastError==""、NextAttemptAt==nil、PublishAt==新時間
}

func TestClaimDueOnlyOnceAndRespectsNextAttempt(t *testing.T) {
    p := mustSchedule(t, r, "s1", T0.Add(time.Minute))
    got, _ := r.ClaimDue(ctx); require.Nil(t, got)          // 還沒到
    clk.Advance(time.Minute)
    got, _ = r.ClaimDue(ctx); require.Equal(t, p.ID, got.ID)
    require.Equal(t, Notifying, got.Status)
    again, _ := r.ClaimDue(ctx); require.Nil(t, again)      // 不會再搶到
    require.NoError(t, r.MarkRetry(ctx, p.ID, 1, T0.Add(5*time.Minute), "boom"))
    got, _ = r.ClaimDue(ctx); require.Nil(t, got)            // next_attempt_at 未到
    clk.Set(T0.Add(5 * time.Minute))
    got, _ = r.ClaimDue(ctx); require.Equal(t, 1, got.Attempts)
}

func TestClaimDueConcurrent(t *testing.T) {
    // 排一篇到期；開 8 個 goroutine 同時 ClaimDue；剛好 1 個拿到非 nil，其餘 nil、沒有 error
}

func TestRecoverStale(t *testing.T) {
    // 兩篇被 claim：一篇 claimed_at = T0-3m、一篇 = T0-1m（直接用 SQL 設）
    n, err := r.RecoverStale(ctx, 2*time.Minute)
    require.NoError(t, err); require.Equal(t, 1, n)
    // 舊的那篇 Status==Failed，LastError=="提醒過程中斷，請確認信箱後再手動重試"
}

func TestUnscheduleRetryMarkPostedDelete(t *testing.T) {
    // Scheduled→Unschedule→Draft；Failed→Retry→Scheduled 且 PublishAt==now、Attempts==0；
    // Notified→MarkPosted→Posted 且 PostedAt 有值；Scheduled→Delete 回 ErrInvalidTransition；Draft→Delete 後 Get 回 ErrNotFound
}
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/post/`
Expected: FAIL

- [ ] **Step 3: 實作 Repo**

使用者端每個變更方法的流程：`Get`（帶 session）→ `Next(current, ev)` → `UPDATE posts SET ... WHERE id = $1 AND session_id = $2 AND status = $3`；影響 0 列時回 `ErrConflict`（被別人先改了）。`Schedule` 在 `Draft` 用 `EvSchedule`、在 `Scheduled` 也用 `EvSchedule`（改時間），並重設 `attempts=0, next_attempt_at=NULL, last_error=''`。`Retry` 把 `publish_at` 設成 now。

`ClaimDue` 單一陳述式：

```sql
UPDATE posts SET status = 'notifying', claimed_at = $1, updated_at = $1
WHERE id = (SELECT id FROM posts
            WHERE status = 'scheduled' AND publish_at <= $1
              AND (next_attempt_at IS NULL OR next_attempt_at <= $1)
            ORDER BY publish_at
            LIMIT 1
            FOR UPDATE SKIP LOCKED)
RETURNING <所有欄位>
```

`MarkRetry`／`MarkFailed`／`MarkNotified` 的 `WHERE` 都帶 `status='notifying'`。

- [ ] **Step 4: 執行，確認通過**

Run: `cd backend && go test ./internal/post/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add backend/internal/post
git commit -m "feat(backend): 貼文 repository 與到期搶單"
```

---

### Task 4: 排程 worker

**Files:**
- Create: `backend/internal/scheduler/worker.go`
- Test: `backend/internal/scheduler/worker_test.go`

**Interfaces:**
- Consumes: Task 3 的 `Repo.ClaimDue / MarkNotified / MarkRetry / MarkFailed / RecoverStale`
- Produces:
  - `type Notifier interface{ Notify(ctx context.Context, p post.Post) error }`
  - `func Retryable(err error) error`、`func IsRetryable(err error) bool`（包一個未匯出的型別，`errors.As` 判斷）
  - `type InAppNotifier struct{}`（`Notify` 回 nil；狀態變更本身就是通知）
  - `type NotifierFor func(ctx context.Context, p post.Post) Notifier`
  - `const MaxAttempts = 4`；`func Backoff(failures int) time.Duration`：1→30s、2→2m、3→8m
  - `NewWorker(repo *post.Repo, pick NotifierFor, clk clock.Clock, log *slog.Logger) *Worker`
  - `(*Worker).Tick(ctx) (int, error)`：一直 `ClaimDue` 處理到沒有為止，回傳處理篇數
  - `(*Worker).Run(ctx, interval time.Duration)`：先 `RecoverStale(ctx, 2*time.Minute)`，之後每 interval `Tick`，直到 ctx 結束

- [ ] **Step 1: 寫測試**（假 notifier：`type fakeNotifier struct{ errs []error; calls int }`，依序回傳 errs，用完回 nil）

```go
func TestTickNotifies(t *testing.T) {
    // 排一篇 T0+1m；Advance 1m；Tick → 1；post.Status==Notified；notifier.calls==1
}

func TestRetryBackoffThenFail(t *testing.T) {
    n := &fakeNotifier{errs: []error{Retryable(e), Retryable(e), Retryable(e), Retryable(e)}}
    // 到期後 Tick：Status==Scheduled、Attempts==1、NextAttemptAt==now+30s
    // Advance 30s、Tick：Attempts==2、NextAttemptAt==now+2m
    // Advance 2m、Tick：Attempts==3、NextAttemptAt==now+8m
    // Advance 8m、Tick：Status==Failed、Attempts==4、LastError 含 e 的訊息
    require.Equal(t, 4, n.calls)
}

func TestNonRetryableFailsImmediately(t *testing.T) {
    // errs: []error{errors.New("bad request")} → Tick 後 Status==Failed、Attempts==1
}

func TestTickTwiceDoesNotDoubleNotify(t *testing.T) {
    // 到期後連續 Tick 兩次 → calls==1
}

func TestRunRecoversStaleOnStart(t *testing.T) {
    // 用 SQL 塞一篇 notifying、claimed_at=T0-3m；ctx 立刻 cancel 前呼叫 Run（interval 1h）
    // → 那篇變 Failed
}
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/scheduler/`
Expected: FAIL

- [ ] **Step 3: 實作**

處理一篇：`err := pick(ctx, p).Notify(ctx, p)`；nil → `MarkNotified`；否則 `failures := p.Attempts + 1`，若 `IsRetryable(err) && failures < MaxAttempts` → `MarkRetry(failures, now+Backoff(failures))`，否則 `MarkFailed(failures, err.Error())`。每次 Notify 用 `context.WithTimeout(ctx, 30*time.Second)`。

- [ ] **Step 4: 執行，確認通過**

Run: `cd backend && go test ./internal/scheduler/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add backend/internal/scheduler
git commit -m "feat(backend): 排程 worker 與重試退避"
```

---

### Task 5: session、cookie、登入限速、每日額度

**Files:**
- Create: `backend/internal/auth/session.go`、`backend/internal/auth/ratelimit.go`、`backend/internal/usage/usage.go`
- Test: `backend/internal/auth/session_test.go`、`backend/internal/auth/ratelimit_test.go`、`backend/internal/usage/usage_test.go`

**Interfaces:**
- Produces:
  - `type Role string`；`Owner`、`Guest`
  - `type Session struct{ ID string; Role Role; ExpiresAt time.Time }`
  - `NewSessions(db *sql.DB, clk clock.Clock, secret string) *Sessions`
  - `(*Sessions).Create(ctx, role Role) (Session, error)`（owner 30 天、guest 24 小時）
  - `(*Sessions).Get(ctx, id string) (Session, error)`（過期或不存在回 `ErrNoSession`）
  - `(*Sessions).Delete(ctx, id string) error`、`(*Sessions).DeleteExpired(ctx) (int, error)`
  - `(*Sessions).CookieValue(id string) string`（`id + "." + base64url(HMAC-SHA256(secret, id))`）、`(*Sessions).ParseCookie(v string) (id string, ok bool)`（用 `hmac.Equal`）
  - `const CookieName = "sid"`
  - `(*Sessions).Middleware(next http.Handler) http.Handler`：沒有合法 session 時回 401 `{"error":{"code":"unauthorized",...}}`；有的話放進 context
  - `auth.FromContext(ctx) (Session, bool)`、`auth.WithSession(ctx, s) context.Context`（測試用）
  - `NewLimiter(max int, window time.Duration, clk clock.Clock) *Limiter`；`(*Limiter).Allow(key string) bool`（固定時間窗，記憶體 map，加 mutex）
  - `auth.ClientIP(r *http.Request) string`：`X-Forwarded-For` 第一段，沒有就 `RemoteAddr` 的 host
  - `usage.New(db *sql.DB, clk clock.Clock, guestLimit, globalLimit int) *Usage`
  - `(*Usage).Consume(ctx, s auth.Session) error`：擁有者直接回 nil；訪客先檢查全站再檢查 session，超過回 `ErrGlobalLimit` 或 `ErrSessionLimit`，沒超過兩個計數都 +1（同一個 transaction）
  - `(*Usage).Remaining(ctx, s auth.Session) (int, error)`：擁有者回 -1
  - 日期鍵：`clk.Now().In(Asia/Taipei).Format("2006-01-02")`；scope 為 `"global"` 或 `"session:"+id`

- [ ] **Step 1: 寫測試**

```go
func TestCookieRoundTripAndTamper(t *testing.T) {
    v := s.CookieValue("abc")
    id, ok := s.ParseCookie(v); require.True(t, ok); require.Equal(t, "abc", id)
    _, ok = s.ParseCookie("abd" + v[3:]); require.False(t, ok)
    _, ok = s.ParseCookie("garbage"); require.False(t, ok)
}

func TestGuestExpiresAfter24h(t *testing.T) {
    g, _ := s.Create(ctx, Guest)
    clk.Advance(24*time.Hour + time.Second)
    _, err := s.Get(ctx, g.ID); require.ErrorIs(t, err, ErrNoSession)
    n, _ := s.DeleteExpired(ctx); require.Equal(t, 1, n)
}

func TestMiddleware401WithoutCookie(t *testing.T) { /* httptest，期望 401 且 body code=="unauthorized" */ }

func TestLimiterFiveAMinute(t *testing.T) {
    for i := 0; i < 5; i++ { require.True(t, l.Allow("1.2.3.4")) }
    require.False(t, l.Allow("1.2.3.4"))
    require.True(t, l.Allow("5.6.7.8"))
    clk.Advance(time.Minute)
    require.True(t, l.Allow("1.2.3.4"))
}

func TestUsageLimits(t *testing.T) {
    u := usage.New(db, clk, 2, 3)
    // g1 Consume 兩次 OK，第三次 ErrSessionLimit；g2 Consume 一次 OK（全站 3），g2 再一次 ErrGlobalLimit
    // owner Consume 不受影響，Remaining(owner)==-1，Remaining(g1)==0
    // 時間前進到台北隔天 00:00 → g1 又能 Consume
}
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/auth/ ./internal/usage/`
Expected: FAIL

- [ ] **Step 3: 實作**（`time.LoadLocation("Asia/Taipei")`；Dockerfile 要帶 tzdata，或 import `time/tzdata`——在 `usage` 裡 `import _ "time/tzdata"`）

- [ ] **Step 4: 執行，確認通過**

Run: `cd backend && go test ./internal/auth/ ./internal/usage/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add backend/internal/auth backend/internal/usage
git commit -m "feat(backend): session、登入限速與每日額度"
```

---

### Task 6: Email 提醒與 LinkedIn 預填網址

**Files:**
- Create: `backend/internal/notify/email.go`、`backend/internal/notify/share.go`
- Test: `backend/internal/notify/email_test.go`、`backend/internal/notify/share_test.go`

**Interfaces:**
- Consumes: `scheduler.Notifier`、`scheduler.Retryable`、`post.Post`
- Produces:
  - `notify.ShareURL(content string) string` → `"https://www.linkedin.com/feed/?shareActive=true&text=" + url.QueryEscape(content)`
  - `notify.Subject(content string) string` → `"該發 LinkedIn 了：" + 第一個非空行，超過 40 個 rune 截斷加 "…"`
  - `type Email struct{ APIKey, From, To, AppBaseURL, BaseURL string; HTTP *http.Client }`（`BaseURL` 空字串時用 `https://api.resend.com`）實作 `scheduler.Notifier`

- [ ] **Step 1: 先查 Resend 文件**

確認 `POST /emails` 的欄位（`from`、`to`、`subject`、`html`、`text`）與是否支援 `Idempotency-Key` header。支援就照下面做；不支援就拿掉 header，並在 README 的設計決策註明「重寄風險靠 `notifying` 啟動復原處理」。

- [ ] **Step 2: 寫測試**

```go
func TestShareURLEncodes(t *testing.T) {
    u := ShareURL("Go 排程 🚀\n#golang & more")
    parsed, err := url.Parse(u); require.NoError(t, err)
    require.Equal(t, "www.linkedin.com", parsed.Host)
    require.Equal(t, "Go 排程 🚀\n#golang & more", parsed.Query().Get("text"))
    require.Equal(t, "true", parsed.Query().Get("shareActive"))
}

func TestSubjectTruncatesByRune(t *testing.T) {
    s := Subject("\n" + strings.Repeat("排", 50) + "\n第二行")
    require.True(t, utf8.ValidString(s))
    require.Equal(t, "該發 LinkedIn 了："+strings.Repeat("排", 40)+"…", s)
}

func TestEmailSendsRequest(t *testing.T) {
    // httptest server 記錄 request；Notify 一篇 ID "p1"、PublishAt T0 的貼文
    // 期望：POST /emails；Authorization "Bearer key"；Idempotency-Key "post-p1-<T0 unix>"；
    // body.to == ["me@x.com"]；body.text 含貼文內容與 ShareURL(content)；body.html 含 ShareURL（HTML escape 後）
}

func TestEmailErrorClassification(t *testing.T) {
    // 伺服器回 429 → IsRetryable true；500 → true；422 → false；連線失敗（server 先 Close）→ true
}
```

- [ ] **Step 3: 執行，確認失敗**

Run: `cd backend && go test ./internal/notify/`
Expected: FAIL

- [ ] **Step 4: 實作**（HTML 用 `html/template`，內容段落保留換行用 `white-space: pre-wrap`；按鈕連到 ShareURL；另一個連結到 `AppBaseURL`）

- [ ] **Step 5: 執行，確認通過**

Run: `cd backend && go test ./internal/notify/`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add backend/internal/notify
git commit -m "feat(backend): email 提醒與 LinkedIn 預填網址"
```

---

### Task 7: LLM 介面、Claude 實作、對話存取

**Files:**
- Create: `backend/internal/agent/llm.go`、`backend/internal/agent/conversation.go`、`backend/internal/agent/prompt.go`
- Test: `backend/internal/agent/llm_test.go`、`backend/internal/agent/conversation_test.go`

**Interfaces:**
- Produces:
  - `type LLM interface{ Next(ctx context.Context, history []json.RawMessage, tools []ToolDef) (*Reply, error) }`
  - `type Reply struct{ StopReason string; Raw json.RawMessage /* assistant 訊息的 param JSON：{"role":"assistant","content":[...]} */; Text string; ToolUses []ToolUse }`
  - `type ToolUse struct{ ID, Name string; Input json.RawMessage }`
  - `NewClaude(apiKey string) LLM`
  - `const SystemPrompt`（prompt.go）
  - `NewConversations(db *sql.DB, clk clock.Clock) *Conversations`
  - `type Conversation struct{ ID, SessionID string; Messages []json.RawMessage; PendingResults []json.RawMessage; Status string; UpdatedAt time.Time }`
  - `(*Conversations).Create(ctx, sessionID) (Conversation, error)`、`Get(ctx, sessionID, id) (Conversation, error)`（他人的回 `ErrNotFound`）
  - `(*Conversations).Begin(ctx, sessionID, id string, from string) (Conversation, error)`：條件式把 `status` 從 `from` 改成 `running`；不符時回 `ErrBusy`（目前是 running）或 `ErrAwaitingApproval`（目前是 awaiting_approval）
  - `(*Conversations).Save(ctx, c Conversation) error`：寫回 messages、pending_results、status
  - `(*Conversations).Abort(ctx, id string, status string) error`：只改回狀態，不動訊息
  - `type Action struct{ ID, ConversationID, ToolUseID, ToolName string; Input json.RawMessage; Seq int; Status, RejectReason string }`
  - `(*Conversations).AddActions(ctx, convID string, uses []ToolUse) ([]Action, error)`
  - `(*Conversations).GetAction(ctx, sessionID, actionID string) (Action, error)`（經 conversation 驗 session）
  - `(*Conversations).DecideAction(ctx, actionID string, approve bool, reason string) error`：`WHERE status='pending'`，0 列回 `ErrAlreadyDecided`
  - `(*Conversations).ActionsFor(ctx, convID string) ([]Action, error)`（依 seq）

**歷史格式決定：** 對話歷史存成 `[]json.RawMessage`，每筆就是送給 API 的 message JSON。Claude 實作送出時用 SDK 的 `option.WithJSONSet("messages", history)` 直接覆蓋 request body 的 `messages`，避免 SDK param 型別無法從 JSON 還原的問題；回覆的 assistant 訊息用 `resp.ToParam()` 再 `json.Marshal` 存成 Raw（包含 thinking 區塊，原樣保留）。

- [ ] **Step 1: 讀 SDK 文件**

讀 claude-api skill 的 `go/claude-api/README.md`、`go/claude-api/tool-use.md`（Manual Loop 一節）與 `shared/model-migration.md` 的 refusal／fallbacks 段落，確認：beta 端點 `client.Beta.Messages.New`、`Betas` 寫法、`anthropic.BetaFallbacksParamOfDefault()`、adaptive thinking 與 `OutputConfig.Effort` 的欄位名。名字以編譯器為準。

- [ ] **Step 2: 寫 Claude 請求組裝的測試**（不打真 API：`option.WithBaseURL(httptest server)`）

```go
func TestClaudeRequestShape(t *testing.T) {
    // 假伺服器回一個 fixture JSON：stop_reason "tool_use"，content = [thinking, text "好", tool_use{id:"tu1",name:"create_draft",input:{...}}]
    // 期望 request body：model=="claude-opus-5-5"、max_tokens==16000、thinking.type=="adaptive"、
    // output_config.effort=="low"、fallbacks=="default"、header anthropic-beta 含 "server-side-fallback-2026-07-01"、
    // system 為 SystemPrompt、messages 與傳入的 history 逐字相同、tools[*].strict==true
    // 期望 Reply：StopReason=="tool_use"、Text=="好"、ToolUses[0].Name=="create_draft"、
    // Raw 解析後 role=="assistant" 且 content 長度 3（thinking 保留）
}
```

- [ ] **Step 3: 寫對話存取測試**

```go
func TestBeginGuardsStatus(t *testing.T) {
    c, _ := cs.Create(ctx, "s1")
    _, err := cs.Begin(ctx, "s1", c.ID, "idle"); require.NoError(t, err)
    _, err = cs.Begin(ctx, "s1", c.ID, "idle"); require.ErrorIs(t, err, ErrBusy)
    require.NoError(t, cs.Abort(ctx, c.ID, "awaiting_approval"))
    _, err = cs.Begin(ctx, "s1", c.ID, "idle"); require.ErrorIs(t, err, ErrAwaitingApproval)
    _, err = cs.Get(ctx, "s2", c.ID); require.ErrorIs(t, err, ErrNotFound)
}

func TestDecideActionOnce(t *testing.T) {
    acts, _ := cs.AddActions(ctx, c.ID, []ToolUse{{ID: "tu1", Name: "schedule_post", Input: json.RawMessage(`{}`)}})
    require.NoError(t, cs.DecideAction(ctx, acts[0].ID, true, ""))
    require.ErrorIs(t, cs.DecideAction(ctx, acts[0].ID, false, "x"), ErrAlreadyDecided)
}

func TestMessagesRoundTrip(t *testing.T) {
    // Save 一組含中文、emoji、thinking signature 的 raw messages，再 Get，逐 byte 相等（json 經 compact 比較）
}
```

- [ ] **Step 4: 執行，確認失敗**

Run: `cd backend && go test ./internal/agent/`
Expected: FAIL

- [ ] **Step 5: 實作**

SystemPrompt 內容（prompt.go，原文寫入）：

```
你是幫軟體工程師寫 LinkedIn 技術貼文的助理。
- 語氣：工程師分享自己學到的技術，具體、有一個清楚的重點，段落短，結尾 3 到 5 個 hashtag。
- 語言：使用者沒指定就寫中文；使用者要英文就寫英文。
- 寫好就用 create_draft 存起來，在回覆裡簡短說明重點，請使用者看看要不要修改。
- 使用者說要改，用 update_draft 修改同一篇。
- 使用者表示滿意後，才可以問他想在什麼時候發，並用 schedule_post 排程。排程是提醒他發文，不會自動發出去。
- 時間以台灣時間（Asia/Taipei）理解。傳給工具的時間一律用 RFC 3339 並帶 +08:00，例如 2026-12-17T09:00:00+08:00。
- 每則使用者訊息後面會附 <current_time>，那是現在時間。
- 工具回傳錯誤時，依錯誤訊息修正後再試，或向使用者說明。
```

`Reply.Text` 是所有 text 區塊串起來；`StopReason` 直接用 API 的字串。

- [ ] **Step 6: 執行，確認通過**

Run: `cd backend && go test ./internal/agent/`
Expected: PASS

- [ ] **Step 7: Commit**

```bash
git add backend/internal/agent backend/go.mod backend/go.sum
git commit -m "feat(backend): Claude 客戶端與對話存取"
```

---

### Task 8: agent 工具

**Files:**
- Create: `backend/internal/agent/tools.go`
- Test: `backend/internal/agent/tools_test.go`

**Interfaces:**
- Consumes: Task 3 的 `post.Repo`
- Produces:
  - `type ToolDef struct{ Name, Description string; Schema map[string]any }`（`Schema` 帶 `additionalProperties: false` 與 `required`；Task 7 的 Claude 實作把它轉成 strict tool）
  - `var Tools []ToolDef`：`create_draft{content string, language "zh"|"en"}`、`update_draft{post_id, content}`、`list_posts{status: "all"|6 個狀態}`、`schedule_post{post_id, publish_at}`、`unschedule_post{post_id}`
  - `func RequiresApproval(name string) bool`（`schedule_post`、`unschedule_post` 為 true）
  - `NewToolExecutor(posts *post.Repo) *ToolExecutor`
  - `(*ToolExecutor).Execute(ctx, sessionID, name string, input json.RawMessage) (result string, isError bool)`：成功回 JSON 字串（`{"post": <Post JSON>}` 或 `{"posts":[...]}`）；錯誤回中文說明且 `isError=true`，**不回 Go error**

- [ ] **Step 1: 寫測試**

```go
func TestSchedulePostRejectsMissingOffsetAndPast(t *testing.T) {
    p := mustCreate(t, repo, "s1")
    res, isErr := ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"2026-12-17T09:00:00"}`))
    require.True(t, isErr); require.Contains(t, res, "時區")
    res, isErr = ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"2026-12-15T09:00:00+08:00"}`))
    require.True(t, isErr); require.Contains(t, res, "過去")
    res, isErr = ex.Execute(ctx, "s1", "schedule_post", js(`{"post_id":"`+p.ID+`","publish_at":"2026-12-17T09:00:00+08:00"}`))
    require.False(t, isErr); require.Contains(t, res, `"status":"scheduled"`)
}

func TestToolsAreSessionScoped(t *testing.T) {
    p := mustCreate(t, repo, "s1")
    res, isErr := ex.Execute(ctx, "s2", "update_draft", js(`{"post_id":"`+p.ID+`","content":"x"}`))
    require.True(t, isErr); require.Contains(t, res, "找不到")
}

func TestCreateDraftTooLong(t *testing.T) { /* 3001 個 rune → isErr 且訊息含 "3000" */ }
func TestUnknownToolAndBadJSON(t *testing.T) { /* 未知工具名、input 非 JSON → isErr，不 panic */ }
func TestListPostsFilter(t *testing.T) { /* status "all" 回全部；"draft" 只回草稿 */ }
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/agent/ -run Tool`
Expected: FAIL

- [ ] **Step 3: 實作**（時間用 `time.Parse(time.RFC3339, s)`；先檢查字串是否以 `Z` 或 `±hh:mm` 結尾，沒有就回「時間要帶時區，例如 +08:00」；把 `post.Err*` 對應成中文訊息）

- [ ] **Step 4: 執行，確認通過**

Run: `cd backend && go test ./internal/agent/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agent
git commit -m "feat(backend): agent 工具與 session 隔離"
```

---

### Task 9: agent 回合迴圈與同意流程

**Files:**
- Create: `backend/internal/agent/agent.go`、`backend/internal/agent/view.go`
- Test: `backend/internal/agent/agent_test.go`、`backend/internal/agent/view_test.go`

**Interfaces:**
- Consumes: Task 7 的 `LLM`、`Conversations`；Task 8 的 `ToolExecutor`、`RequiresApproval`、`Tools`；Task 5 的 `auth.Session`、`usage.Usage`
- Produces:
  - `New(llm LLM, convs *Conversations, exec *ToolExecutor, posts *post.Repo, use *usage.Usage, clk clock.Clock) *Agent`
  - `const MaxCallsPerTurn = 10`
  - `(*Agent).Send(ctx, s auth.Session, convID, text string) (View, error)`
  - `(*Agent).Decide(ctx, s auth.Session, actionID string, approve bool, reason string) (View, error)`
  - `(*Agent).View(ctx, s auth.Session, convID string) (View, error)`
  - 錯誤：`ErrLLM`（包住原錯誤）；其餘沿用 `ErrNotFound`、`ErrBusy`、`ErrAwaitingApproval`、`ErrAlreadyDecided`、`usage.ErrSessionLimit`、`usage.ErrGlobalLimit`
  - `type View struct{ ID, Status string; Items []Item; Notice string }`
  - `type Item struct{ Kind string /* "user"|"assistant"|"tool"|"approval" */; Text string; Tool string; PostID string; Action *ActionView }`
  - `type ActionView struct{ ID, Tool, Status, PostContent string; PublishAt *time.Time }`

**回合演算法**（`run` 是 Send 與 Decide 共用的內部函式）：

```
Send:
  usage.Consume(s)                       // 超額直接回錯，不動對話
  c = convs.Begin(s.ID, convID, "idle")
  start = len(c.Messages)
  c.Messages += user{ [text], [ "<current_time>" + now(+08:00 RFC3339) + "</current_time>" ] }
  run(c, start)

run(c, start):
  for calls := 0; calls < MaxCallsPerTurn; calls++:
    reply, err = llm.Next(c.Messages, Tools)
    if err: c.Messages = c.Messages[:start]; convs.Save(c with status idle); return ErrLLM
    c.Messages += reply.Raw
    if reply.StopReason == "refusal": status idle, Notice="這個請求被拒絕了，換個說法試試"; save; return
    if reply.StopReason != "tool_use": status idle; save; return
    results = []   // 依 tool_use 順序
    approvals = []
    for each use in reply.ToolUses:
      if RequiresApproval(use.Name): approvals += use; results += placeholder(use.ID)
      else: results += tool_result(use.ID, exec.Execute(...))
    if approvals 非空:
      c.PendingResults = results; status awaiting_approval; save; convs.AddActions(approvals); return
    c.Messages += user{ results..., current_time 文字區塊 }
  // 超過上限
  status idle; Notice="這個回合太長了，先停在這裡"; save; return

Decide:
  a = convs.GetAction(s.ID, actionID)                // 他人 → ErrNotFound
  convs.DecideAction(a.ID, approve, reason)          // 已決定 → ErrAlreadyDecided
  if 同一 conversation 還有 pending: return View（仍是 awaiting_approval）
  usage.Consume(s)                                   // 超額：狀態維持 awaiting_approval，回錯
  c = convs.Begin(s.ID, a.ConversationID, "awaiting_approval")
  start = len(c.Messages)
  依 actions 把 c.PendingResults 裡的 placeholder 換成：
     approved → exec.Execute(...) 的結果
     rejected → is_error tool_result「使用者拒絕了這個動作。理由：<reason 或 "未提供">」
  c.Messages += user{ results..., current_time }；c.PendingResults = []
  run(c, start)
```

`Decide` 若 LLM 失敗：工具已執行（例如已排程），把 `c.Messages` 回退到 `start` 會讓 Claude 看不到結果。所以 Decide 的失敗處理例外：保留含 tool_result 的 user 訊息，狀態設 idle，回 `ErrLLM`；下次 Send 時若最後一則是 user 訊息，就把新文字併進那則 user 訊息的 content，不新增一則。這個規則寫在 `Send` 裡並有測試。

**View 轉換**（`view.go`，從 raw JSON 用泛型 map 解析，不依賴 SDK 型別）：user 的 text 區塊 → `user`（跳過 `<current_time>` 開頭的區塊與 tool_result）；assistant 的 text → `assistant`；assistant 的 tool_use（不需同意的）→ `tool`，`Text` 用中文摘要（「已建立草稿」「已修改草稿」「查看了貼文列表」），`PostID` 從 tool_result 取；需要同意的 tool_use → `approval`，帶 `ActionView`（`PostContent` 從 posts 讀，讀不到給空字串；`PublishAt` 從 input 解析）。thinking 區塊一律不出現。

- [ ] **Step 1: 寫測試**（`fakeLLM` 依序回傳預先寫好的 `Reply`，並記錄每次收到的 history）

```go
func TestSendRunsToolsUntilEndTurn(t *testing.T) {
    // 回覆1：tool_use create_draft；回覆2：end_turn 文字「草稿好了」
    v, err := a.Send(ctx, guest, conv, "幫我寫 Go context")
    // 期望：一篇 draft 被建立；v.Status=="idle"；Items 依序 user、tool(已建立草稿, PostID)、assistant(草稿好了)
    // fakeLLM 第二次收到的 history 最後一則是 user，含 tool_result 與 <current_time>
}

func TestScheduleWaitsForApproval(t *testing.T) {
    // 回覆1：同一則含 update_draft 與 schedule_post 兩個 tool_use
    v, _ := a.Send(...)
    // update_draft 已執行；post 仍是 draft；v.Status=="awaiting_approval"；最後一個 Item 是 approval
    _, err := a.Send(ctx, guest, conv, "再說一句"); require.ErrorIs(t, err, ErrAwaitingApproval)
    // Decide 同意，回覆2：end_turn
    v, _ = a.Decide(ctx, guest, actionID, true, "")
    // post 變 scheduled；fakeLLM 收到的 user 訊息含兩個 tool_result，順序同 tool_use，皆非 error
}

func TestRejectSendsErrorResult(t *testing.T) {
    // Decide(false, "時間不對") → tool_result is_error==true 且內容含「時間不對」；post 仍 draft
}

func TestDecideTwiceReturnsAlreadyDecided(t *testing.T) {
    // 第一次 Decide 成功；第二次同 actionID → ErrAlreadyDecided；post 只被排程一次（fakeLLM 只被呼叫預期次數）
}

func TestApproveAfterPostChangedReturnsToolError(t *testing.T) {
    // 等待同意時，直接用 repo.Delete 刪掉那篇；Decide 同意 → 不回 error，送給 LLM 的 tool_result is_error==true 且含「找不到」
}

func TestTurnLimit(t *testing.T) {
    // fakeLLM 永遠回 list_posts 的 tool_use → 共呼叫 10 次後停；v.Notice 非空；Status=="idle"
}

func TestLLMErrorRollsBack(t *testing.T) {
    // Send 時 fakeLLM 回 error → ErrLLM；對話 messages 長度不變；Status=="idle"
}

func TestRefusal(t *testing.T) { /* StopReason "refusal" → Notice 非空，Status idle */ }

func TestGuestLimitStopsBeforeLLM(t *testing.T) {
    // usage guestLimit=1：第一次 Send OK，第二次 ErrSessionLimit，fakeLLM 未被呼叫第二次
}

func TestViewHidesThinkingAndTime(t *testing.T) { /* view_test：含 thinking 與 current_time 的歷史 → 不出現在 Items */ }
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/agent/`
Expected: FAIL

- [ ] **Step 3: 實作 agent.go 與 view.go**

- [ ] **Step 4: 執行，確認通過**

Run: `cd backend && go test ./internal/agent/ -race`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add backend/internal/agent
git commit -m "feat(backend): agent 回合迴圈與同意流程"
```

---

### Task 10: HTTP API 與組裝

**Files:**
- Create: `backend/internal/httpapi/server.go`、`backend/internal/httpapi/auth_handlers.go`、`backend/internal/httpapi/conversation_handlers.go`、`backend/internal/httpapi/post_handlers.go`
- Modify: `backend/cmd/server/main.go`
- Test: `backend/internal/httpapi/server_test.go`

**Interfaces:**
- Consumes: 前面所有 task
- Produces:
  - `httpapi.Deps{ Sessions *auth.Sessions; LoginLimiter *auth.Limiter; Usage *usage.Usage; Posts *post.Repo; Agent *agent.Agent; OwnerPassword string; CookieSecure bool }`
  - `httpapi.New(d Deps) http.Handler`
  - API 路徑與 body 依規格第 11 節，再加 `POST /api/posts/{id}/mark-posted`。JSON 形狀：
    - `GET /api/me` → `{"role":"guest","remaining_today":17}`（擁有者 `-1`）
    - Post → `{"id","content","language","status","publish_at","attempts","last_error","notified_at","posted_at","created_at","updated_at"}`
    - `GET /api/posts` → `{"posts":[...]}`
    - Conversation → `View` 的 JSON（`{"id","status","items":[...],"notice"}`）
    - `POST /api/conversations/{id}/messages` body `{"text"}`；`POST /api/actions/{id}/reject` body `{"reason"}`
    - `PATCH /api/posts/{id}` body `{"content"?: string, "publish_at"?: string}`
    - `POST /api/posts/{id}/schedule` body `{"publish_at"}`
  - 錯誤對應：

    | 錯誤 | HTTP | code |
    |---|---|---|
    | 無 session | 401 | `unauthorized` |
    | 密碼錯 | 401 | `bad_password` |
    | 登入限速 | 429 | `too_many_attempts` |
    | `ErrNotFound`（posts／agent） | 404 | `not_found` |
    | `ErrInvalidTransition`、`ErrConflict` | 409 | `invalid_state` |
    | `ErrBusy` | 409 | `busy` |
    | `ErrAwaitingApproval` | 409 | `awaiting_approval` |
    | `ErrAlreadyDecided` | 409 | `already_decided` |
    | `ErrPastTime`、`ErrTooLong`、壞 JSON、時間格式錯 | 422 | `invalid_input` |
    | `ErrSessionLimit` | 429 | `session_limit` |
    | `ErrGlobalLimit` | 429 | `global_limit` |
    | `ErrLLM` | 502 | `llm_error` |
    | 其他 | 500 | `internal`（訊息不外洩細節，細節寫 log） |

- [ ] **Step 1: 寫測試**（`store.OpenTest`＋fakeLLM＋fake clock，透過 `httptest.NewServer(httpapi.New(deps))` 與 `cookiejar`）

```go
func TestGuestFlowEndToEnd(t *testing.T) {
    // POST /api/auth/guest → 200，Set-Cookie sid HttpOnly、SameSite=Lax
    // GET /api/me → role guest、remaining_today 20
    // POST /api/conversations → id；POST messages（fakeLLM：create_draft 後 schedule_post）→ status awaiting_approval
    // POST /api/actions/{id}/approve → status idle；GET /api/posts → 一篇 scheduled
}

func TestCrossSessionAccessIs404(t *testing.T) {
    // 訪客 A 建立 post、conversation、pending action；訪客 B 對這三種 id 的 GET/PATCH/POST/DELETE 全部 404 code not_found
}

func TestLoginRateLimitAndWrongPassword(t *testing.T) {
    // 錯密碼 5 次 401 bad_password，第 6 次 429 too_many_attempts；正確密碼 → role owner
}

func TestErrorShapes(t *testing.T) {
    // 未登入 GET /api/posts → 401 {"error":{"code":"unauthorized","message":...}}
    // 排程過去時間 → 422 invalid_input；刪除已排程貼文 → 409 invalid_state
}

func TestPostEndpoints(t *testing.T) {
    // PATCH content、schedule、unschedule、retry（先用 SQL 設成 failed）、mark-posted（先設 notified）、delete draft
}
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/httpapi/`
Expected: FAIL

- [ ] **Step 3: 實作**（Go 1.22+ `mux.Handle("POST /api/posts/{id}/schedule", ...)`，`r.PathValue("id")`；request body 上限 `http.MaxBytesReader` 64KB；cookie：`Path=/`、`HttpOnly`、`SameSite=Lax`、`Secure=d.CookieSecure`、`MaxAge` 對應 session 期限；logout 清 cookie 並刪 session）

- [ ] **Step 4: 改 main.go 組裝**

建立 `clock.Real{}`、`store.Open(ctx, cfg.DatabaseURL)`、repos、`agent.NewClaude(cfg.AnthropicAPIKey)`、worker；`NotifierFor`：查 session role，owner 且 `cfg.ResendAPIKey != "" && cfg.OwnerEmail != ""` 用 `notify.Email`，否則 `scheduler.InAppNotifier{}`（查不到 session 也用 InApp）。背景 goroutine：`worker.Run(ctx, 5*time.Second)`；每小時 `sessions.DeleteExpired`。HTTP：`/healthz`、`/api/` 交給 `httpapi.New(...)`，其他路徑先回 404（Task 11 換成 `web.Handler()`）。

- [ ] **Step 5: 執行全部測試並手動試跑**

Run: `cd backend && go vet ./... && go test ./... -race`
Expected: PASS

Run（需要真的 API key，Emily 執行或在 shell 已有 `ANTHROPIC_API_KEY` 時）：

```bash
cd backend && OWNER_PASSWORD=dev SESSION_SECRET=dev COOKIE_SECURE=false go run ./cmd/server   # 預設連本機開發庫
# 另一個終端
curl -s -c /tmp/c -X POST localhost:8080/api/auth/guest
curl -s -b /tmp/c -X POST localhost:8080/api/conversations
curl -s -b /tmp/c -X POST localhost:8080/api/conversations/<id>/messages -d '{"text":"幫我寫一篇關於 Go context 取消的貼文"}'
```

Expected: 回傳 items 含一則 `tool`（已建立草稿）與一則 `assistant` 說明。

- [ ] **Step 6: Commit**

```bash
git add backend
git commit -m "feat(backend): HTTP API 與服務組裝"
```

---

### Task 11: React＋Vite 骨架、Go embed、API client、登入頁

**Files:**
- Create: `frontend/`（Vite 產生）、`frontend/vite.config.ts`（修改）、`frontend/src/main.tsx`（修改：Router＋QueryClientProvider）、`frontend/src/lib/api.ts`、`frontend/src/lib/types.ts`、`frontend/src/pages/LoginPage.tsx`、`frontend/src/pages/MainPage.tsx`（先放空殼）
- Create: `backend/internal/web/web.go`、`backend/internal/web/dist/.gitkeep`、`.gitignore`（忽略 `backend/internal/web/dist/*`，保留 `.gitkeep`）
- Modify: `backend/cmd/server/main.go`（非 `/api/` 路徑改掛 `web.Handler()`）
- Test: `backend/internal/web/web_test.go`

**Interfaces:**
- Consumes: Task 10 的 API 與 JSON 形狀
- Produces:
  - `web.Handler() http.Handler`（內部呼叫 `web.HandlerFS(fsys fs.FS) http.Handler`）：`//go:embed all:dist`；路徑對應到檔案就回檔案；找不到檔案且不是 `/api/` 開頭就回 `index.html`（SPA fallback）；沒有 `index.html` 時回 503「前端尚未 build」
  - `types.ts`：`Post`、`PostStatus`、`Me`、`ConversationView`、`Item`、`ActionView`（欄位名與後端 JSON 完全一致）
  - `api.ts`：`class ApiError extends Error { code: string; status: number }`；函式 `me()`、`loginOwner(password)`、`loginGuest()`、`logout()`、`createConversation()`、`getConversation(id)`、`sendMessage(id, text)`、`approve(actionId)`、`reject(actionId, reason)`、`listPosts()`、`updatePost(id, patch)`、`schedulePost(id, publishAt)`、`unschedulePost(id)`、`retryPost(id)`、`markPosted(id)`、`deletePost(id)`；全部打相對路徑 `/api/...`、`credentials: "same-origin"`
  - 路由：`/login` → `LoginPage`，`/` → `MainPage`

- [ ] **Step 1: 寫 web handler 測試**

```go
func TestSPAFallback(t *testing.T) {
    h := HandlerFS(fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}, "assets/a.js": {Data: []byte("js")}})
    // GET /assets/a.js → "js"；GET /login → "<html>app</html>"；GET /api/nope → 404
}
func TestNoIndex503(t *testing.T) { /* HandlerFS(fstest.MapFS{}) → GET / 回 503 */ }
```

- [ ] **Step 2: 執行，確認失敗**

Run: `cd backend && go test ./internal/web/`
Expected: FAIL

- [ ] **Step 3: 實作 `web.go`，main.go 改掛 `web.Handler()`**

- [ ] **Step 4: 建前端專案**

```bash
npm create vite@latest frontend -- --template react-ts
cd frontend && npm i && npm i react-router-dom @tanstack/react-query && npm i -D tailwindcss @tailwindcss/vite
```

`vite.config.ts`：加 `tailwindcss()` plugin；`server.proxy = { "/api": "http://localhost:8080" }`；`build.outDir = "../backend/internal/web/dist"`、`build.emptyOutDir = true`。`package.json` 的 `build` script 結尾加 `&& touch ../backend/internal/web/dist/.gitkeep`（build 會清空資料夾）。`src/index.css` 換成 `@import "tailwindcss";`。

- [ ] **Step 5: 寫 types、api client、路由、登入頁**

登入頁：標題「LinkedIn 發文助理」；一句說明「跟 AI 聊你學到的技術，它幫你寫成貼文，並在你想發的時間提醒你。」；主按鈕「以訪客試用」（呼叫 `loginGuest` 後導到 `/`）；下方小字「訪客的提醒是 app 內通知，不會寄信，也不會發到 LinkedIn。」；摺疊區「擁有者登入」放密碼框。錯誤 `bad_password` 顯示「密碼錯誤」，`too_many_attempts` 顯示「嘗試太多次，請一分鐘後再試」。

- [ ] **Step 6: 驗證**

Run: `cd frontend && npm run lint && npm run build && cd ../backend && go test ./internal/web/ && go build ./...`
Expected: 全部成功，`backend/internal/web/dist/index.html` 存在

手動：
1. 開發模式：後端 `COOKIE_SECURE=false go run ./cmd/server`，前端 `npm run dev`，開 `http://localhost:5173/login` 按「以訪客試用」，DevTools 看到 `sid` cookie 且導到 `/`。
2. 正式模式：`npm run build` 後重啟 Go，開 `http://localhost:8080/login` 一樣能用，在 `/` 重新整理不會 404。

- [ ] **Step 7: Commit**

```bash
git add frontend backend/internal/web backend/cmd/server .gitignore
git commit -m "feat(frontend): React＋Vite 骨架、Go embed 前端、登入頁"
```

---

### Task 12: 主畫面（聊天、確認卡、預設題目、貼文列表、提醒）

**Files:**
- Modify: `frontend/src/pages/MainPage.tsx`
- Create: `frontend/src/components/Chat.tsx`、`frontend/src/components/ApprovalCard.tsx`、`frontend/src/components/PresetTopics.tsx`、`frontend/src/components/PostsPanel.tsx`、`frontend/src/components/PostEditor.tsx`、`frontend/src/components/ReminderToast.tsx`、`frontend/src/config/presets.ts`、`frontend/src/lib/linkedin.ts`、`frontend/src/lib/time.ts`

**Interfaces:**
- Consumes: Task 11 的 `api.ts`、`types.ts`
- Produces:
  - `presets.ts`：`export const PRESET_TOPICS: string[]`，4 筆：
    `"幫我寫一篇：React Native 升級新架構踩到的坑"`、
    `"幫我寫一篇：deeplink 解碼卡頓是怎麼修好的"`、
    `"幫我寫一篇：用 Go 寫排程，怎麼避免重複發送"`、
    `"幫我寫一篇：怎麼用 MSW 在 App 裡做 API mock"`
  - `linkedin.ts`：`shareUrl(content: string): string`（與後端 `ShareURL` 相同格式，用 `encodeURIComponent`）
  - `time.ts`：`formatTaipei(iso: string): string`（`Intl.DateTimeFormat("zh-TW", {timeZone: "Asia/Taipei", ...})`）、`toRfc3339Taipei(local: string): string`（`<input type="datetime-local">` 的值加 `:00+08:00`）

- [ ] **Step 1: 實測 LinkedIn 預填網址（Emily 手動）**

在已登入 LinkedIn 的瀏覽器開 `https://www.linkedin.com/feed/?shareActive=true&text=%E6%B8%AC%E8%A9%A6%20%23golang`。
- 發文框自動打開且有「測試 #golang」→ 照用 `shareUrl`。
- 沒有 → `linkedin.ts` 改成 `copyAndOpen(content)`：`navigator.clipboard.writeText(content)` 後開 `https://www.linkedin.com/feed/`，並顯示「內容已複製，貼上即可」；後端 `notify.ShareURL` 的 email 按鈕文字改成「打開 LinkedIn」，信裡內容照舊。

- [ ] **Step 2: 實作主畫面**

- `MainPage.tsx`：`me()` 回 401 時導到 `/login`。桌面（`lg:`）左右兩欄：左 Chat、右 PostsPanel；小螢幕上方分頁切換「聊天／貼文」。頂部列：「LinkedIn 發文助理」、身分（訪客顯示「訪客・今天剩 N 次」）、「新對話」、「登出」。
- 目前對話 id 存在 `localStorage`（key `conversationId`）；沒有或 404 時 `createConversation()`。
- `Chat`：訊息清單依 `items` 畫——`user` 右側氣泡、`assistant` 左側氣泡（保留換行）、`tool` 一行灰字摘要（有 `post_id` 時可點，點了讓右側對應貼文高亮並捲到可見）、`approval` 用 `ApprovalCard`。送出中顯示「思考中…」並停用輸入框。`items` 為空時顯示 `PresetTopics`，點了直接 `sendMessage`。`notice` 非空時在最下方顯示黃色提示。
- `ApprovalCard`：標題依工具（「排程提醒」／「取消排程」），內容預覽（最多 6 行，可展開），`publish_at` 用 `formatTaipei`；按鈕「同意」「拒絕」，拒絕展開一個可選的理由輸入框再按「送出拒絕」。卡片狀態非 `pending` 時只顯示「已同意」或「已拒絕」。按鈕送出中停用（避免連按）。
- API 錯誤顯示：`session_limit` →「今天的試用次數用完了」；`global_limit` →「今天的 demo 額度用完了，明天再來」；`awaiting_approval` →「請先處理上面的確認卡」；`llm_error` →「AI 暫時沒有回應，請再試一次」；其他顯示 `message`。
- `PostsPanel`：每 10 秒 `listPosts`（TanStack Query `refetchInterval: 10000`），送出訊息或決定確認卡後也 `invalidate`。依狀態分組顯示，順序：已提醒、已排程、草稿、失敗、已發出。每筆：狀態標籤（中文：草稿、已排程、提醒中、已提醒、已發出、失敗）、時間、內容前兩行、「在 LinkedIn 開啟」按鈕（任何狀態都有）。點開進 `PostEditor`。
- `PostEditor`（對話框）：`draft`/`scheduled` 可編輯內容與時間（`datetime-local`），按鈕依狀態：草稿「排程」「刪除」；已排程「更新」「取消排程」；失敗顯示 `last_error` 與「重試」；已提醒「我已發出」。
- `ReminderToast`：比對前後兩次 `listPosts`，有貼文新變成 `notified` 時在右下角跳「該發文了：<第一行>」，附「在 LinkedIn 開啟」與「我已發出」。

- [ ] **Step 3: 驗證**

Run: `cd frontend && npm run lint && npm run build`
Expected: 兩者成功

手動（後端＋`npm run dev` 同時跑，開 `http://localhost:5173`，有真的 API key）：
1. 訪客登入，點第一個預設題目 → 看到「已建立草稿」與說明，右側出現草稿。
2. 回「可以，明天早上九點提醒我」→ 出現排程確認卡，時間顯示台北時間 09:00。
3. 按同意 → 右側變「已排程」。
4. 在 PostEditor 把時間改成 1 分鐘後 → 約 1 分鐘內跳出「該發文了」，狀態變「已提醒」；按「我已發出」變「已發出」。
5. 按「在 LinkedIn 開啟」→ 開新分頁（依 Step 1 結果）。

- [ ] **Step 4: Commit**

```bash
git add frontend
git commit -m "feat(frontend): 聊天、確認卡、貼文列表與提醒"
```

---

### Task 13: Docker、Railway、CI

**Files:**
- Create: `Dockerfile`、`.dockerignore`、`railway.json`、`.github/workflows/ci.yml`

**Interfaces:**
- Consumes: Task 10 的 `cmd/server`、Task 11 的 `web` 與 Vite 設定

- [ ] **Step 1: Dockerfile（三階段，context 是 repo 根目錄）**

1. `node:22` 階段：複製 `frontend/`，`npm ci && npm run build`
2. `golang:1.27` 階段：複製 `backend/`，再把第 1 階段的產物複製到 `internal/web/dist`，`CGO_ENABLED=0 go build -o /server ./cmd/server`
3. `gcr.io/distroless/static-debian12`：只放 `/server`，`EXPOSE 8080`

`.dockerignore`：`**/node_modules`、`.git`、`docs`。

- [ ] **Step 2: railway.json**

```json
{ "$schema": "https://railway.com/railway.schema.json",
  "build": { "builder": "DOCKERFILE", "dockerfilePath": "Dockerfile" },
  "deploy": { "healthcheckPath": "/healthz", "restartPolicyType": "ON_FAILURE" } }
```

欄位名以 Railway 文件為準，寫之前查一次。

- [ ] **Step 3: CI**

`.github/workflows/ci.yml`：push 與 PR 觸發。
- job `backend`：`services.postgres`（image `postgres:17`，`POSTGRES_PASSWORD=postgres`，`POSTGRES_DB=test`，health check `pg_isready`，port 5432）；env `TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/test?sslmode=disable`；setup-go（`go-version-file: backend/go.mod`）；`go vet ./...`；`go test ./... -race`。
- job `frontend`：setup-node 22、`npm ci`、`npm run lint`、`npm run build`。
- job `docker`：`docker build .`（本機沒有 Docker，靠 CI 驗證映像檔能建）。

- [ ] **Step 4: Commit 並推上去，看 CI**

```bash
git add Dockerfile .dockerignore railway.json .github
git commit -m "chore: Dockerfile、Railway 設定與 CI"
```

推上去後用 `gh run watch`（以 YenYuD 的 token）看 CI，三個 job 都綠才算完成。

- [ ] **Step 5: 部署（需要 Emily 的帳號，逐項請她做或授權）**

1. Railway 新專案 → Deploy from GitHub repo（`YenYuD/linkedin-post-agent`）
2. 同專案加 PostgreSQL；在 app 服務的變數設 `DATABASE_URL=${{Postgres.DATABASE_URL}}`
3. 其他變數：`ANTHROPIC_API_KEY`、`OWNER_PASSWORD`、`SESSION_SECRET`（`openssl rand -hex 32`）、`RESEND_API_KEY`、`OWNER_EMAIL`、`APP_BASE_URL`（Railway 給的網址）
4. Settings → Networking → Generate Domain；`curl https://<domain>/healthz`
5. Anthropic Console 設每月花費上限

Expected: 從 Railway 網址完成 Task 12 Step 3 的 1～4；擁有者登入後排程 1 分鐘後的提醒，收到 email。

---

### Task 14: README 與展示素材

**Files:**
- Create: `README.md`

- [ ] **Step 1: 寫 README**

段落：一句話介紹與 demo 網址；影片（Emily 錄好後放連結或 GIF）；功能；架構圖、agent 回合循序圖、狀態機（從規格第 5、8、10 節複製 Mermaid）；設計決策（為什麼自己寫 agent 迴圈而不用 Tool Runner／Managed Agents、怎麼跨 HTTP 請求暫停等同意、怎麼避免重複提醒——`FOR UPDATE SKIP LOCKED`＋idempotency key＋中斷不自動重寄、為什麼提醒發文而不是自動發文、為什麼前後端包成一個執行檔、訪客防濫用）；本機啟動（`brew install postgresql@17`、建兩個資料庫、後端環境變數、`go run`、`npm run dev`）；測試（`go test ./...`）。

- [ ] **Step 2: 檢查 Mermaid 能在 GitHub 正常顯示**（推上去後打開 repo 首頁看）

- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs: README 與設計決策"
```

---

## 延伸（時間夠才做）

依規格第 17 節：配圖卡片（Claude Design 匯出 HTML＋`chromedp` 截圖）→ 聊天串流（SSE）。各自另開計畫。
