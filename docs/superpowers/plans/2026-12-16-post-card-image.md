# 貼文配圖卡片 實作計畫

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** AI 寫草稿時一併產生卡片內容，伺服器用 headless Chrome 把 Emily 的模板截成 PNG，畫面和提醒信都能下載。

**Architecture:** 新的 `internal/card` package 負責卡片資料、驗證、HTML 模板、截圖與簽章網址。`posts.card` 存 JSONB。工具 `create_draft`／`update_draft` 多一個 `card` 參數。HTTP 多兩個路由：登入後的預覽／下載，和信裡用的簽章公開網址。

**Tech Stack:** `github.com/chromedp/chromedp`、`html/template`、`embed`；Docker 執行環境 `debian:bookworm-slim` + `chromium`。

**Spec:** `docs/superpowers/specs/2026-12-16-post-card-image-design.md`（上層：`docs/superpowers/specs/2026-12-15-linkedin-post-agent-design.md`）

## Global Constraints

- 沿用主計畫的 Global Constraints（`docs/superpowers/plans/2026-12-16-linkedin-post-agent.md`）。LLM 已改為 OpenAI，工具 schema 是 `strict: true`：所有屬性都要列在 required，選填的值用空字串表示。
- 卡片限制（以 rune 計）：標題 1～30 字（不含換行），最多一個 `\n`；重點 2～3 條，每條 1～25 字；程式碼最多 8 行、每行 70 字；標籤 1～24 字。
- 圖片 1200 × 1200 PNG。同時最多 2 張截圖，每張 20 秒上限。
- 簽章網址 7 天有效，金鑰用 `SESSION_SECRET`。
- 模板來源：`~/Downloads/linkedin-card-with-code.html`（Emily 在 Claude Design 做的），只把示範文字換成模板變數，不改樣式。
- git 的 `add` 和 `commit` 分兩個指令；只推 `feat/mvp`。

## Review Focus

1. **卡片欄位含 `<script>`、`&`、引號、emoji**：截出來是字面文字，不會變成 HTML。→ Task 1 `TestHTMLEscapesFields`。
2. **伺服器沒有 Chrome 或 Chrome 當掉**：預覽回 503 `card_unavailable`，提醒信照寄。→ Task 3 `TestCardUnavailableIs503`、`TestEmailLinksCardWithoutRendering`。
3. **簽章網址被竄改或過期**：回 404，看不出貼文是否存在。→ Task 3 `TestSignedCardURL`。
4. **訪客拿別人的貼文 id 要配圖**：404。→ Task 3 `TestCrossSessionCardIs404`。
5. **舊貼文沒有卡片**：畫面不顯示配圖區塊，API 回 404，信裡沒有配圖連結。→ Task 2 `TestPostWithoutCard`、Task 3 `TestEmailWithoutCard`。

---

### Task 1: `internal/card`：資料、驗證、模板、截圖、簽章

**Files:**
- Create: `backend/internal/card/card.go`、`card.html.tmpl`、`render.go`、`sign.go`、`card_test.go`

**Interfaces — Produces:**
```go
type Card struct {
    Title  string   `json:"title"`
    Points []string `json:"points"`
    Code   string   `json:"code"`
    Tag    string   `json:"tag"`
}
var ErrInvalid = errors.New("invalid card") // 用 fmt.Errorf("%w: 中文說明", ErrInvalid) 包出原因
func (c Card) Validate() error
func HTML(c Card) ([]byte, error)                 // 填好模板的完整 HTML
type Renderer struct{ /* 共用 allocator、semaphore(2) */ }
func NewRenderer(execPath string) *Renderer        // execPath 空字串＝讓 chromedp 自己找
func (r *Renderer) Render(ctx context.Context, c Card) ([]byte, error) // PNG；20 秒上限
func (r *Renderer) Close()
var ErrUnavailable = errors.New("card renderer unavailable")         // 啟動 Chrome 或截圖失敗都包成這個
func SignURL(secret []byte, base, postID string, exp time.Time) string // base + "/api/public/cards/{id}?exp=<unix>&sig=<hex>"
func VerifySig(secret []byte, postID, exp, sig string, now time.Time) bool
```

- [ ] **Step 1: 寫失敗的測試**（`card_test.go`）
  - `TestValidate`：表格測試。合法：標題 30 字、含一個換行；2 條與 3 條重點；程式碼空字串；8 行×70 字程式碼。不合法（`errors.Is(err, ErrInvalid)`）：空標題、31 字標題、兩個換行、1 條重點、4 條重點、26 字重點、空重點、9 行程式碼、71 字的一行、空標籤、25 字標籤。
  - `TestHTMLEscapesFields`：標題 `<script>alert(1)</script> & "x"`、重點含 `😀`，輸出包含 `&lt;script&gt;`、`&amp;`，不含 `<script>alert`。
  - `TestHTMLTitleLineBreak`：標題 `第一行\n第二行` → 輸出含 `第一行<br>第二行`。
  - `TestHTMLHidesCodeWhenEmpty`：`Code: ""` → 輸出不含 `class="code"`。
  - `TestRenderPNG`：`exec.LookPath` 找不到 Chrome（`google-chrome`、`chromium`、`chromium-browser`，mac 用 `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome`）就 `t.Skip`；否則 Render 回來的位元組用 `image.DecodeConfig` 解得 PNG、1200×1200。
  - `TestRenderUnavailable`：`NewRenderer("/nonexistent/chrome").Render` 回 `errors.Is(err, ErrUnavailable)`。
  - `TestSignedURLRoundTrip`：簽出來的網址解析 query 後 `VerifySig` 為 true；改 sig 一字、改 postID、改 exp、`now` 超過 exp → false。

- [ ] **Step 2: 跑 `cd backend && go test ./internal/card/`**，Expected：編譯失敗（package 不存在）。

- [ ] **Step 3: 實作**
  - `card.html.tmpl`：複製 Emily 的 `linkedin-card-with-code.html`，示範內容換成 `{{range}}`／`{{if .Code}}`；標題用 `{{range $i, $l := .TitleLines}}{{if $i}}<br>{{end}}{{$l}}{{end}}`；用 `//go:embed` 載入、`html/template` 解析。eyebrow「學習筆記」保留。
  - `Render`：`chromedp.NewExecAllocator` 只建一次（`sync.Once`），flags 加 `chromedp.NoSandbox`、`chromedp.Headless`、`chromedp.DisableGPU`；每張圖開新 tab，`chromedp.EmulateViewport(1200,1200)`，用 `page.SetDocumentContent` 放入 HTML，`chromedp.Evaluate("document.fonts.ready.then(()=>true)", &ok, awaitPromise)`，`chromedp.CaptureScreenshot`。
  - `SignURL`／`VerifySig`：HMAC-SHA256 over `postID + "|" + exp`，hex；比對用 `hmac.Equal`。

- [ ] **Step 4: 跑 `go test ./internal/card/ -race`**，Expected：PASS（`TestRenderPNG` 在本機有 Chrome 會真的跑）。另外把 Render 的結果寫到 `$CLAUDE_JOB_DIR/tmp/card.png` 用眼睛看一次，跟 Emily 的原稿一致。

- [ ] **Step 5: Commit** `feat(backend): 配圖卡片模板與截圖`

---

### Task 2: 存卡片、工具參數

**Files:**
- Modify: `backend/internal/store/schema.sql`、`backend/internal/post/repo.go`、`backend/internal/agent/tools.go`、`backend/internal/agent/prompt.go`
- Test: `backend/internal/post/repo_test.go`、`backend/internal/agent/tools_test.go`

**Interfaces:**
- Consumes: `card.Card`、`Card.Validate`
- Produces:
  - `post.Post` 多 `Card *card.Card \`json:"card"\``
  - `func (r *Repo) Create(ctx, sessionID, content, language string, c *card.Card) (Post, error)`
  - `func (r *Repo) UpdateContent(ctx, sessionID, id, content string, c *card.Card) (Post, error)` — `c == nil` 代表卡片不變（畫面手動改內容走這條）
  - `func (r *Repo) GetByID(ctx, id string) (Post, error)` — 不看 session，只給簽章網址用
  - `ErrBadCard`（包 `card.ErrInvalid` 的原因）

- [ ] **Step 1: 寫失敗的測試**
  - `TestCreateStoresCard`、`TestUpdateContentNilKeepsCard`、`TestUpdateContentReplacesCard`、`TestPostWithoutCard`（`Card == nil`，JSON 為 `"card":null`）、`TestCreateRejectsInvalidCard`（`errors.Is(err, ErrBadCard)`）、`TestGetByID`。
  - tools：`TestCreateDraftWithCard`（工具輸入含 `card`，存進去）、`TestCreateDraftInvalidCardIsToolError`（4 條重點 → `isErr == true`，訊息是 Validate 的中文原因）、`TestToolSchemasStrict`（`card` 在 create_draft、update_draft 的 required 裡，`card` 自己的四個欄位也都 required、`additionalProperties:false`）。

- [ ] **Step 2: 跑 `go test ./internal/post/ ./internal/agent/`**，Expected：編譯失敗。

- [ ] **Step 3: 實作**
  - schema：`ALTER TABLE posts ADD COLUMN IF NOT EXISTS card JSONB;`
  - repo 所有 SELECT 欄位清單加 `card`，掃進 `[]byte` 再解成 `*card.Card`。
  - tools：`card` schema 為 object，`points` 是 `{"type":"array","items":{"type":"string"}}`。description 寫明上限，並說「標題超過 12 字時用 \n 斷在語意完整的地方；標籤寫技術領域，例如 Backend · Go；沒有適合的程式碼就給空字串」。
  - prompt：加一句「每次建立或修改草稿都要附上配圖卡片內容」。
  - 呼叫端（httpapi 的 PATCH、agent 測試）跟著改簽章，PATCH 傳 `nil`。

- [ ] **Step 4: 跑 `go vet ./... && go test ./... -race`**，Expected：全綠。

- [ ] **Step 5: Commit** `feat(backend): 草稿附帶配圖卡片內容`

---

### Task 3: HTTP 路由與提醒信

**Files:**
- Modify: `backend/internal/httpapi/server.go`、`post_handlers.go`、`backend/internal/notify/email.go`、`backend/cmd/server/main.go`、`backend/internal/config/config.go`
- Test: `backend/internal/httpapi/server_test.go`、`backend/internal/notify/email_test.go`

**Interfaces:**
- Consumes: `card.Renderer`、`card.SignURL`、`card.VerifySig`、`Repo.GetByID`
- Produces:
  - `Deps` 多 `Cards CardRenderer`（interface：`Render(ctx, card.Card) ([]byte, error)`）、`CardSecret []byte`
  - `GET /api/posts/{id}/card`（要登入）：PNG；`?download=1` 加 `Content-Disposition: attachment; filename="linkedin-card.png"`
  - `GET /api/public/cards/{id}?exp=&sig=`（不用登入）
  - `notify.Email` 多 `CardURL func(post.Post) string`（回空字串＝不放連結）
  - config 多 `CHROME_PATH`（選填）

- [ ] **Step 1: 寫失敗的測試**
  - `TestCardPNG`：假 renderer 回固定位元組；`Content-Type: image/png`、`Cache-Control: private, max-age=60`；`?download=1` 有 attachment header。
  - `TestCrossSessionCardIs404`、`TestCardMissingIs404`（貼文沒卡片 → 404 `not_found`）。
  - `TestCardUnavailableIs503`：假 renderer 回 `card.ErrUnavailable` → 503，錯誤 code `card_unavailable`。
  - `TestSignedCardURL`：正確簽章 → 200 且是 attachment；錯 sig、過期、別的 id → 404。
  - `TestEmailLinksCardWithoutRendering`：`CardURL` 回網址時，HTML 和純文字都含「下載配圖」與該網址（HTML 裡 `&` 要正確跳脫成 `&amp;`）。
  - `TestEmailWithoutCard`：`CardURL` 回空字串 → 不含「下載配圖」。

- [ ] **Step 2: 跑測試**，Expected：FAIL。

- [ ] **Step 3: 實作**；main 裡 `CardURL` 在 `p.Card != nil` 時回 `card.SignURL(secret, cfg.AppBaseURL, p.ID, now+7天)`，否則空字串；`Renderer` 在 main 建立、shutdown 時 `Close()`。

- [ ] **Step 4: 跑 `go vet ./... && go test ./... -race`**，Expected：全綠。

- [ ] **Step 5: Commit** `feat(backend): 配圖預覽、下載與信裡的配圖連結`

---

### Task 4: 前端、Docker、部署

**Files:**
- Modify: `frontend/src/lib/types.ts`、`frontend/src/components/PostEditor.tsx`、`Dockerfile`、`README.md`

- [ ] **Step 1: 前端**：`Post` 型別加 `card: {title; points; code; tag} | null`。PostEditor 在 `post.card` 存在時顯示預覽 `<img src="/api/posts/{id}/card?v={updated_at}">`（載入中顯示灰底、失敗顯示「配圖暫時產生不出來」）和「下載配圖」連結（`?download=1`），旁邊一行小字「LinkedIn 發文時記得自己把圖片加進去」。
- [ ] **Step 2: 跑 `cd frontend && npm run lint && npm run build`**，Expected：沒有錯誤。
- [ ] **Step 3: Dockerfile 執行階段** 換成 `debian:bookworm-slim`，`apt-get install --no-install-recommends chromium fonts-noto-cjk fonts-jetbrains-mono ca-certificates`，建非 root 使用者，`ENV CHROME_PATH=/usr/bin/chromium`。本機 `docker build`（沒有 Docker 就靠 CI 的 docker job）。
- [ ] **Step 4: 瀏覽器實測**（agent-browser）：本機起後端＋前端，請 AI 寫一篇，打開貼文看到預覽、按下載拿到 PNG，截圖存證。
- [ ] **Step 5: README** 功能段加「配圖」，設計決策加一段「為什麼在伺服器截圖、為什麼信裡給簽章連結不給附件」。
- [ ] **Step 6: Commit** `feat(frontend): 配圖預覽與下載`、`chore: 執行環境加 Chromium 與字型`、`docs: README 配圖`，推 `feat/mvp`，`railway up` 部署，在正式網址實測一次預覽與信裡的連結。
