# LinkedIn 發文助理

會動手做事、但有影響的動作一定先問你的 AI agent：聊聊你學到的技術，它寫成 LinkedIn 貼文和配圖，經你同意後排程，時間到了提醒你發。

A full-stack AI agent (Go, React, PostgreSQL) that drafts LinkedIn posts, pauses for human approval before scheduling, and reminds you when it's time to post.

**[線上試用](https://app-production-fe54bf14.up.railway.app)**：按「以訪客試用」，不用註冊。

![操作示範：選題目、產生草稿、同意排程、收到提醒](docs/images/demo.gif)

## 重點

| | 做了什麼 |
|---|---|
| **AI agent** | 自己寫的工具呼叫迴圈。遇到需要同意的動作就把狀態存進資料庫並停下，關掉分頁之後再回來也能接著跑 |
| **前端** | React + TypeScript。聊天、確認卡、貼文列表與編輯器，共用 TanStack Query 的資料；桌面雙欄、手機分頁 |
| **後端** | Go 標準庫寫的 HTTP API，貼文狀態轉換集中在一個狀態機，不合法的操作一律擋下 |
| **可靠性** | 排程存在 PostgreSQL，用 `SKIP LOCKED` 避免重複處理，寄信失敗會退避重試，並帶 idempotency key |
| **安全** | 訪客資料依 session 隔離、每日額度、登入限速、簽章 cookie 與下載連結 |
| **交付** | 前後端包成一個執行檔。GitHub Actions 跑後端測試（含 race 檢查）、前端 lint 與 build、Docker build，合併到 `main` 且全部通過後自動部署到 Railway |

每個選擇的理由和取捨寫在 **[設計決策](docs/design-decisions.md)**；想看白話版的系統說明，請看[架構說明](docs/architecture-guide.md)。

## 畫面

| 草稿與配圖 | 排程前先徵求同意 |
|---|---|
| ![agent 寫好的草稿與配圖](docs/images/draft.png) | ![排程確認卡](docs/images/approval.png) |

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
| 前端 | React、TypeScript、Vite、Tailwind CSS、TanStack Query、React Router |
| 後端 | Go（標準庫 `net/http`、`database/sql` + pgx），沒有用 web 框架 |
| 資料庫 | PostgreSQL |
| LLM | OpenAI Chat Completions 的 function calling，包在 `LLM` interface 後面 |
| 其他 | Resend（email）、chromedp + Chromium（配圖截圖） |
| 部署 | Docker（Debian slim）、Railway、GitHub Actions |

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
