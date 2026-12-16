# LinkedIn 發文助理

跟 AI 聊你最近學到的技術，它幫你寫成 LinkedIn 貼文，經過你同意後排程，時間到了寄信提醒你發文。內容會先填好在 LinkedIn 的發文框裡，要不要發由你自己按。

An AI agent that turns what you learned at work into LinkedIn posts, asks for your approval before scheduling, and reminds you to post when it's time.

**Demo：** https://app-production-fe54bf14.up.railway.app （按「以訪客試用」，不用註冊）

<!-- 影片：錄好後放這裡 -->

## 功能

- **聊天寫貼文**：說出主題，agent 寫好草稿並存起來；說「改短一點」就修改同一篇。也可以直接點預設題目開始。
- **有影響的動作先問你**：排程和取消排程都會跳出確認卡，按「同意」才執行。按「拒絕」可以附理由，agent 會照理由調整。
- **提醒發文，不自動發文**：時間到了，擁有者會收到 email，訪客會在畫面上收到通知。按「在 LinkedIn 開啟」，發文框已經填好內容。
- **配圖卡片**：AI 寫草稿時一併整理出標題、重點、程式碼和標籤，伺服器排成一張 1200 × 1200 的圖。貼文視窗可以預覽和下載，擁有者的提醒信裡也有下載連結。
- **貼文管理**：右側列表依狀態分組（已提醒、已排程、草稿、失敗、已發出），可以直接改內容、改時間、取消、重試、標記已發出。
- **訪客試用**：不用註冊，每人每天 20 次，全站每天 300 次；訪客資料 24 小時後自動刪除。

## 架構

```mermaid
flowchart LR
  B[瀏覽器]
  subgraph Railway
    subgraph Go 執行檔
      FE[React 靜態檔<br/>用 embed 包進來]
      API[HTTP API]
      AG[Agent 迴圈]
      W[排程 worker]
    end
    DB[(PostgreSQL)]
  end
  LLM[OpenAI API]
  EM[Resend email]
  LI[LinkedIn 發文框<br/>使用者自己開啟]

  B -- 同一個網域 --> FE
  B -- /api/* --> API
  API --> AG
  AG --> LLM
  API --> DB
  AG --> DB
  W --> DB
  W -- Notifier interface --> EM
  EM -. 信裡的連結 .-> LI
  B -. 「在 LinkedIn 開啟」 .-> LI
```

| 層 | 技術 |
|---|---|
| 後端 | Go（標準庫 `net/http`、`database/sql` + pgx），沒有用 web 框架 |
| 資料庫 | PostgreSQL |
| LLM | OpenAI Chat Completions，function calling（`gpt-5.4-mini`），直接打 HTTP，包在 `LLM` interface 後面 |
| 前端 | React + Vite + TypeScript + Tailwind + TanStack Query |
| 部署 | Docker（distroless）→ Railway |

### 一個 agent 回合怎麼跑

```mermaid
sequenceDiagram
  participant U as 使用者
  participant API as Go API
  participant M as LLM
  participant DB as PostgreSQL

  U->>API: 送出訊息
  API->>DB: 扣額度；對話狀態 idle → running（條件式更新）
  loop 直到不再呼叫工具、遇到需要同意的工具，或達到 10 次上限
    API->>M: 歷史 + 工具定義
    M-->>API: 回覆（可能含 tool_calls）
    API->>API: 不需同意的工具直接執行
  end
  alt 有需要同意的工具
    API->>DB: 存歷史、暫存的工具結果、pending_actions；狀態 awaiting_approval
    API-->>U: 文字 + 確認卡
    Note over U,API: 這裡 HTTP 請求已經結束，可以隔很久才回來
    U->>API: 同意 / 拒絕（另一個 HTTP 請求）
    API->>API: 同意就執行；拒絕就回傳錯誤結果（附理由）
    API->>M: 帶所有工具結果繼續迴圈
  end
  API->>DB: 存歷史，狀態 idle
  API-->>U: 最後的回覆
```

### 貼文狀態機

```mermaid
stateDiagram-v2
  [*] --> draft: 建立草稿
  draft --> scheduled: 排程（agent 需同意／使用者直接操作）
  scheduled --> draft: 取消排程
  scheduled --> scheduled: 改內容或時間
  scheduled --> notifying: worker 搶到
  notifying --> notified: 提醒送出
  notifying --> scheduled: 可重試的失敗，次數未滿
  notifying --> failed: 不可重試，或次數用完，或中斷
  notified --> posted: 使用者按「我已發出」
  failed --> scheduled: 手動重試
  draft --> [*]: 刪除
```

所有轉換都集中在 `post.Next(from, event)` 一個函式，每條轉換（含不合法的）都有測試。

## 設計決策

**為什麼自己寫 agent 迴圈，不用 SDK 的 tool runner 或託管 agent。** 這個 agent 需要在「排程」這一步停下來等人同意，而且那個人可能隔幾分鐘、甚至關掉分頁明天才回來。現成的 runner 是一個程序內的迴圈，停不下來也存不起來。自己寫的迴圈每一步都把狀態存進資料庫，所以可以跨 HTTP 請求暫停和繼續。

**怎麼跨請求暫停等同意。** LLM 一次回覆可能同時要求「改草稿」和「排程」。不需同意的工具先執行，結果暫存在 `conversations.pending_results_json`；需要同意的寫進 `pending_actions`，對話狀態改成 `awaiting_approval`。最後一張確認卡決定後，把暫存結果和這次的結果依原本順序一起送回 LLM。幾個防呆：

- 對話狀態用條件式 `UPDATE ... WHERE status = $from` 切換，同一個對話同時只會有一個回合在跑。
- 同意和拒絕用 `WHERE status = 'pending'` 更新，按兩次只有第一次有效。
- 同意時才真正執行工具；如果等待期間貼文被刪了，LLM 會收到錯誤結果並向使用者說明，不會讓 server 出錯。
- 回合跟 HTTP 請求脫鉤（`context.WithoutCancel` + 3 分鐘上限），使用者關掉分頁不會讓對話停在一半；啟動時把殘留的 `running` 改回 `idle`。

**怎麼避免重複提醒。**

1. worker 用 `UPDATE ... WHERE id = (SELECT ... FOR UPDATE SKIP LOCKED)` 搶到期的貼文，開多台也只有一台搶得到（有 8 個 goroutine 同時搶的測試）。
2. 寄信帶 Resend 的 `Idempotency-Key: post-<id>-<排程時間>`，重試不會寄兩封；改時間再排程則是新的 key。
3. 寄到一半程序掛掉的貼文（卡在 `notifying` 超過 2 分鐘），重啟時標成失敗，請使用者確認信箱再手動重試，**不自動重寄**。寧可少提醒一次，也不要重複寄。
4. 可重試的錯誤（429、5xx、網路錯誤）依 30 秒、2 分鐘、8 分鐘退避，最多 4 次；其他錯誤直接失敗。

**為什麼提醒發文，而不是自動發文。** LinkedIn API 不能建立草稿，只能直接發布；我也不想讓程式替我發文。所以時間到只寄提醒，信裡和畫面上的按鈕會開啟 `linkedin.com/feed/?shareActive=true&text=...`，內容已經填好，最後一步由人按。這也是 Buffer 這類工具在不能自動發文的平台上用的做法。

**配圖為什麼在伺服器截圖。** 模板是設計工具匯出的 HTML，用 Go 的 `html/template` 填入內容（所有欄位都會跳脫），再用 headless Chrome（`chromedp`）截成 PNG。這樣圖跟設計稿完全一致，信裡的連結也能用；代價是執行環境要裝 Chromium 和中文字型。Chrome 只啟動一次，同時最多截 2 張、每張 20 秒上限；截圖失敗只影響預覽，不影響提醒。

**信裡為什麼給簽章連結，不直接附圖片。** 每次截圖的位元組不保證一樣，重試寄信時 Resend 會因為同一個 idempotency key 內容不同而拒絕。所以信裡放一個用 HMAC 簽章、7 天有效的下載連結，到期時間由排程時間推算，重試時信件內容完全相同。

**為什麼前後端包成一個執行檔。** React build 出來的檔案用 Go 的 `embed` 包進去，同一個程序提供網頁和 `/api/*`。只有一個網域，cookie 是第一方的，不用處理 CORS；部署只有一個服務加一個資料庫。

**訪客防濫用。**

- 每個訪客每天 20 個回合，全站每天 300 個，用 Postgres 計數（台灣時間換日）。
- 擁有者登入每個 IP 每分鐘最多 5 次。
- 訪客只能動自己的資料：所有查詢都帶 `session_id`，別人的 id 一律回 404（有測試逐一打每個端點）。
- 訪客的提醒只在畫面上顯示，不寄信，避免網站被拿來寄信。

**時間。** 資料庫一律存 UTC `timestamptz`。工具和 API 收到的時間必須帶時區（`+08:00`），沒帶就拒絕，不猜。每次呼叫 LLM 時把台灣現在時間放進 system prompt，讓它能理解「明天早上九點」。

## 本機開發

需要 Go 1.27+、Node 22+、PostgreSQL。

```bash
brew install postgresql@17
brew services start postgresql@17
createdb linkedin_post_agent
createdb linkedin_post_agent_test
```

後端（預設連 `postgres://localhost:5432/linkedin_post_agent`）：

```bash
cd backend
OPENAI_API_KEY=sk-... OWNER_PASSWORD=dev SESSION_SECRET=dev COOKIE_SECURE=false go run ./cmd/server
```

前端（另一個終端機，Vite 會把 `/api` 轉給 `localhost:8080`）：

```bash
cd frontend
npm install
npm run dev   # http://localhost:5173
```

要讓擁有者收到提醒信，再加 `RESEND_API_KEY` 和 `OWNER_EMAIL`。

| 環境變數 | 必填 | 說明 |
|---|---|---|
| `OPENAI_API_KEY` | 是 | |
| `OWNER_PASSWORD` | 是 | 擁有者登入密碼 |
| `SESSION_SECRET` | 是 | cookie 簽章用，`openssl rand -hex 32` |
| `DATABASE_URL` | | 預設本機開發庫 |
| `OPENAI_MODEL` | | 預設 `gpt-5.4-mini` |
| `RESEND_API_KEY`、`OWNER_EMAIL` | | 沒設就只有畫面內提醒 |
| `MAIL_FROM` | | 預設 `onboarding@resend.dev` |
| `APP_BASE_URL` | | 信裡回到 app 的連結 |
| `COOKIE_SECURE` | | 本機 http 要設 `false` |
| `CHROME_PATH` | | 截配圖用的 Chrome；沒設就自動找本機的 Chrome |
| `GUEST_DAILY_LIMIT`、`GLOBAL_DAILY_LIMIT` | | 預設 20、300 |

## 測試

```bash
cd backend && go test ./... -race     # 需要本機 Postgres；每個測試用獨立的 schema
cd frontend && npm run lint && npm run build
```

後端測試不打真的 LLM 和 Resend：LLM 換成照劇本回覆的假實作，Resend 用 `httptest` 假伺服器，時間用可控制的假時鐘。

## 專案結構

```
backend/
  cmd/server/          組裝與啟動
  internal/
    agent/             LLM 客戶端、agent 迴圈、工具、對話存取
    post/              貼文狀態機與 repository
    scheduler/         到期提醒 worker
    notify/            Resend email、LinkedIn 預填網址
    card/              配圖卡片模板、headless Chrome 截圖、簽章連結
    auth/ usage/       session、登入限速、每日額度
    httpapi/           HTTP handler
    store/             schema 與測試用資料庫
    web/               embed 前端
frontend/src/
  pages/ components/ lib/
docs/superpowers/      規格與實作計畫
```
