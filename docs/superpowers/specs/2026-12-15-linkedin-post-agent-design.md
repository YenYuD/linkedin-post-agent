# LinkedIn 發文 agent 技術規格

日期：2026-12-15
期限：2026-12-20（週日）前可展示

## 1. 為什麼做

同事可以內推一個後端職缺，條件是要有全端作品集，後端最好用 Go。這個專案就是那份作品集。

題目參考 Meta 的 Muse：agent 不只回答問題，會實際動手做事，而且有影響的動作都要先經過使用者同意。這裡的「事」是 Emily 自己會用到的：把工作上學到的技術寫成 LinkedIn 貼文，排程在想發的時間提醒她發。

**排程是「提醒發文」，不是自動發文。** Emily 不想讓程式自動發文，LinkedIn API 也不能存成草稿（官方文件：建立貼文時 `lifecycleState` 只接受 `PUBLISHED`）。所以排程時間到，後端寄一封 email 提醒，信裡有貼文內容和「在 LinkedIn 開啟」連結；使用者點開，內容已填在 LinkedIn 發文框，自己按發布。這是 Buffer、Later 這類工具在不能自動發的平台上用的「提醒發文」模式。不串 LinkedIn API。

成功的樣子：
- 面試官打開公開網址，用訪客身分就能試：點一個預設題目（或自己打）→ agent 寫草稿 → 使用者滿意後，agent 提議排程，跳確認卡 → 按同意 → 時間到收到「該發文了」提醒（訪客是 app 內通知，擁有者是 email）。
- 面試官讀 GitHub 程式碼時，看到紮實的 Go 後端：agent 工具呼叫迴圈、可中斷等待使用者同意、持久化排程、重試、狀態機、測試。
- README 有架構圖、設計決策說明和一支操作影片。

## 2. 目標、非目標、反目標

**目標**
- 聊天介面。使用者用自然語言描述想發什麼，agent 透過工具呼叫來建立草稿、修改草稿、排程、取消排程。
- 會改變發文狀態的工具（排程、取消排程）一定要使用者在確認卡上按同意才執行。
- 使用者也可以不透過聊天，直接在貼文列表編輯內容、改時間、取消排程、重試失敗的貼文。
- 排程持久化，伺服器重啟後照常運作。發文失敗自動重試，最終失敗看得到原因。
- 部署成公開網址，訪客可以安全試用。

**非目標（第一版不做）**
- 多使用者註冊。只有「擁有者（Emily）」和「訪客」兩種身分。
- agent 主動提議題目。
- 其他社群平台。
- 貼文數據分析。
- 聊天回覆逐字串流（SSE）。第一版等整段回覆完成再顯示，畫面上顯示「思考中」。

**反目標（做出來但這樣就算失敗）**
- 沒經過使用者同意就排程或發文。
- 任何人的內容被真的發到 LinkedIn（除非使用者自己在 LinkedIn 發文框按發布）。
- 訪客能無上限地燒 Claude 額度。
- 伺服器重啟後排好的貼文消失，或同一篇被發兩次。

## 3. 限制

- 後端 Go（本機 go 1.27.1）、資料庫 PostgreSQL 17（Emily 熟）、前端 React＋Vite。
- 主機用 Railway：程式要 24 小時開著，因為排程 worker 每 5 秒檢查一次；會睡著的免費主機（例如 Render 免費版）和短命函式平台（例如 Vercel）都不行。
- 不申請 LinkedIn 開發者權限，不串 LinkedIn API。
- Instagram 已排除：每篇必須有圖、需要專業帳號綁粉專。

## 4. 做法比較

| 做法 | 取捨 | 結論 |
|---|---|---|
| A. 表單流程（填主題 → 產生 → 改 → 排程） | 最快，但看起來像 AI 寫作工具，不像 agent | 不採用 |
| B. 聊天＋工具呼叫，每個有影響的動作跳確認卡 | 多一到兩天，但就是 Muse 的樣子，也是好講的後端題目 | **採用（Emily 選定）** |

agent 迴圈的實作方式：

| 做法 | 取捨 | 結論 |
|---|---|---|
| Claude Managed Agents（Anthropic 代管迴圈） | 少寫程式碼，但作品集要展示的正是後端怎麼跑迴圈、怎麼暫停等同意 | 不採用 |
| SDK 的 Tool Runner | 迴圈由 SDK 跑，不適合「暫停好幾分鐘、跨 HTTP 請求等使用者按同意」 | 不採用 |
| **自己寫手動迴圈，對話歷史存資料庫** | 可以在需要同意的工具前停下，存檔，等使用者按了再接著跑 | **採用** |

提醒端：做成 `Notifier` interface。擁有者用 `EmailNotifier`（透過 Resend 寄信），訪客用 `InAppNotifier`（只改狀態，前端輪詢時跳通知）。README 說明「多寫一個 LinkedIn 版就能自動發」，但不實作。

## 5. 系統架構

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
  CL[Claude API]
  EM[Resend email]
  LI[LinkedIn 發文框<br/>使用者自己開啟]

  B -- 同一個網域 --> FE
  B -- /api/* --> API
  API --> AG
  AG --> CL
  API --> DB
  AG --> DB
  W --> DB
  W -- Notifier interface --> EM
  EM -. 信裡的連結 .-> LI
  B -. 「在 LinkedIn 開啟」 .-> LI
```

- 整個 app 是一個 Go 執行檔：React build 出來的靜態檔用 Go 的 `embed` 包進去，同一個程序提供網頁和 `/api/*`。瀏覽器只看到一個網域，cookie 是第一方的，不用處理 CORS。
- 開發時 React 用 Vite dev server，靠 Vite 的 proxy 把 `/api` 轉給本機的 Go。
- Go 程序裡同時跑 HTTP server 和排程 worker（goroutine）。部署在 Railway，資料庫用 Railway 的 PostgreSQL。
- worker 搶貼文用 `FOR UPDATE SKIP LOCKED`，就算之後開多台也不會重複提醒。

### Repo 結構

```
linkedin-post-agent/
  backend/        Go module
    cmd/server/   main
    internal/     依功能分 package（store、agent、scheduler、publisher、httpapi、auth）
  frontend/       React＋Vite（TypeScript）
  docs/
  .github/workflows/ci.yml
  README.md
```

套件細分由實作者決定。

## 6. 身分與防濫用

兩種身分，都用 session cookie（`HttpOnly`、`Secure`、`SameSite=Lax`），session 存在資料庫。

| | 擁有者 | 訪客 |
|---|---|---|
| 怎麼進來 | 輸入密碼（環境變數 `OWNER_PASSWORD`） | 登入頁按「以訪客試用」 |
| 資料 | 自己的 | 每個訪客 session 各自隔離，24 小時後刪除 |
| Claude 呼叫上限 | 不限 | 每個 session 每天 20 次 agent 回合 |

另外有全站每日上限（例如每天 300 次 agent 回合，環境變數設定），超過後訪客看到「今天的 demo 額度用完了」。建議 Emily 也在 Anthropic Console 設每月花費上限，當最後一道防線。

登入失敗要限速（同一個 IP 每分鐘 5 次）。

## 7. 資料模型（PostgreSQL）

時間欄位用 `timestamptz`，前端顯示 Asia/Taipei。

**sessions**：`id`、`role`（owner / guest）、`created_at`、`expires_at`

**conversations**：`id`、`session_id`、`messages_json`（送給 Claude 的完整對話歷史）、`status`（idle / running / awaiting_approval）、`created_at`、`updated_at`

**pending_actions**：`id`、`conversation_id`、`tool_use_id`、`tool_name`、`input_json`、`status`（pending / approved / rejected）、`created_at`、`decided_at`

**posts**：`id`、`session_id`、`content`、`language`（zh / en）、`status`、`publish_at`、`attempts`、`next_attempt_at`、`claimed_at`、`last_error`、`notified_at`、`posted_at`、`created_at`、`updated_at`

**usage_counters**：`scope`（session id 或 global）、`date`、`count`

`messages_json` 要能完整還原成 SDK 的訊息型別再送回 Claude（包含 thinking 區塊）。實作第一步要先驗證這個存回去、讀出來的來回轉換沒有遺失欄位。

## 8. 貼文狀態機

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
  notified --> [*]
  posted --> [*]
```

規則：
- 只有 `draft` 和 `scheduled` 可以改內容或時間。
- 排程時間不能早於現在（容許 1 分鐘誤差）。
- 狀態轉換集中在一個地方實作，不合法的轉換回錯誤。每條轉換都要有測試。
- 取消排程直接回到 `draft`，不另外設「已取消」狀態。

## 9. 排程 worker

- 每 5 秒查一次。
- 搶貼文用一個陳述式：子查詢用 `FOR UPDATE SKIP LOCKED` 挑一筆「`status = scheduled` 且 `publish_at <= now` 且（`next_attempt_at` 為空或 `<= now`）」的貼文，外層 `UPDATE` 改成 `notifying`、寫入 `claimed_at`，`RETURNING` 拿到那筆。被別的 worker 鎖住的會被跳過，所以多個 worker 同時跑也不會重複提醒。
- 依貼文所屬 session 的身分選 Notifier，呼叫 `Notify`：
  - 成功：`notified`，寫 `notified_at`。
  - 可重試的錯誤（網路、5xx、429）：`attempts + 1`，用指數退避算 `next_attempt_at`（例如 30 秒、2 分、8 分），狀態回 `scheduled`。最多嘗試 4 次。
  - 不可重試的錯誤（4xx、token 失效）或次數用完：`failed`，寫 `last_error`。
- 啟動時復原：`notifying` 且 `claimed_at` 超過 2 分鐘的，改成 `failed`，錯誤訊息寫「提醒過程中斷，請確認信箱後再手動重試」。**不自動重寄**，避免重複寄信。另外寄信時帶 Resend 的 idempotency key（用貼文 id＋排程時間），就算重試也不會寄兩封。
- 時間來源用可注入的 clock，測試才能控制時間。

```go
type Notifier interface {
    Notify(ctx context.Context, p Post) error
}
```

錯誤要能分辨可不可重試（例如包一個 `RetryableError` 型別）。

## 10. Agent 迴圈

### 模型

- `claude-opus-5-5`，thinking 用 adaptive，`effort` 設 `low`（寫貼文不需要深度推理，省錢省時間）。
- 開啟 server-side fallbacks（`fallbacks: "default"`），遇到誤擋時自動換模型重試。
- 每次回覆前先檢查 `stop_reason`，`refusal` 要顯示友善訊息。
- API 金鑰用環境變數 `ANTHROPIC_API_KEY`。
- Go SDK：`github.com/anthropics/anthropic-sdk-go/v2`。

### 工具

| 工具 | 做什麼 | 需要同意 |
|---|---|---|
| `create_draft` | 建立草稿（內容、語言），回傳草稿 id | 否 |
| `update_draft` | 修改草稿或已排程貼文的內容 | 否 |
| `list_posts` | 列出使用者的貼文（可篩狀態） | 否 |
| `schedule_post` | 把草稿排到某個時間 | **是** |
| `unschedule_post` | 取消排程，回到草稿 | **是** |

所有工具都設 `strict: true`。工具只能動到目前 session 自己的貼文。

### 一個回合怎麼跑

```mermaid
sequenceDiagram
  participant U as 使用者
  participant API as Go API
  participant C as Claude
  participant DB as PostgreSQL

  U->>API: 送出訊息
  API->>DB: 讀對話歷史，狀態改 running
  loop 直到不再呼叫工具，或遇到需要同意的工具
    API->>C: messages + tools
    C-->>API: 回覆（可能含 tool_use）
    API->>API: 不需同意的工具直接執行
  end
  alt 有需要同意的工具
    API->>DB: 存歷史＋pending_action，狀態 awaiting_approval
    API-->>U: 回傳文字＋確認卡
    U->>API: 同意 / 拒絕
    API->>API: 同意就執行；拒絕就回傳 is_error 的 tool_result（附理由）
    API->>C: 帶 tool_result 繼續迴圈
  end
  API->>DB: 存歷史，狀態 idle
  API-->>U: 最後的回覆
```

細節：
- 同一則 Claude 回覆裡如果有多個工具呼叫，不需同意的先執行，需要同意的全部做成確認卡；全部決定完後，所有 `tool_result` 放在同一則 user 訊息送回去。
- `awaiting_approval` 時不接受新訊息，前端要先處理確認卡。
- 單一回合最多 10 次 Claude 呼叫，超過就停並告知使用者，防止無限迴圈。
- Claude 客戶端包在一個 interface 後面，測試時換成假的，測試不打真的 API。

### System prompt 重點

- 你是幫工程師寫 LinkedIn 技術貼文的助理。
- 語氣：工程師分享技術心得，段落短，具體，有一個重點，結尾 3 到 5 個 hashtag。
- 語言：使用者沒指定就用中文，可以寫英文。
- 寫完先用 `create_draft` 存下來，給使用者看，使用者說可以才提議排程。
- 時間以 Asia/Taipei 理解，傳給工具時用 ISO 8601 含時區。
- 現在時間由後端附在每則 user 訊息最後，用 `<current_time>` 文字區塊（只往後加，不改歷史）。

## 11. HTTP API

全部回 JSON。錯誤格式 `{"error": {"code": "...", "message": "..."}}`。

| 方法 | 路徑 | 說明 |
|---|---|---|
| POST | `/api/auth/login` | 擁有者密碼登入 |
| POST | `/api/auth/guest` | 建立訪客 session |
| POST | `/api/auth/logout` | 登出 |
| GET | `/api/me` | 目前身分、今日剩餘額度 |
| POST | `/api/conversations` | 開新對話 |
| GET | `/api/conversations/{id}` | 對話的顯示用訊息＋待確認的動作 |
| POST | `/api/conversations/{id}/messages` | 送訊息，跑一個回合 |
| POST | `/api/actions/{id}/approve` | 同意，接著跑 |
| POST | `/api/actions/{id}/reject` | 拒絕（可附理由），接著跑 |
| GET | `/api/posts` | 貼文列表，可用 `?status=` 篩 |
| PATCH | `/api/posts/{id}` | 改內容或時間 |
| POST | `/api/posts/{id}/schedule` | 直接排程（使用者自己操作，不需確認卡） |
| POST | `/api/posts/{id}/unschedule` | 取消排程 |
| POST | `/api/posts/{id}/retry` | 失敗的重試 |
| POST | `/api/posts/{id}/mark-posted` | 標記「我已發出」 |
| DELETE | `/api/posts/{id}` | 刪除草稿 |
| GET | `/healthz` | 健康檢查 |

「顯示用訊息」是從 `messages_json` 轉出來的簡化版（使用者文字、agent 文字、工具動作摘要），不把 thinking 區塊和原始工具 JSON 丟給前端。

## 12. 前端（React＋Vite）

- TypeScript＋Tailwind＋React Router。資料抓取用 TanStack Query。
- **`/login`**：密碼輸入框，下方「以訪客試用」按鈕，說明訪客的提醒是 app 內通知，不會寄信，也不會發到 LinkedIn。
- **`/`（主畫面）**：桌面版左邊聊天、右邊貼文列表；手機版用分頁切換。
  - 預設題目：新對話時，聊天框上方顯示 4 個題目按鈕，點了直接送出。題目取自 Emily 實際做過的事，例如「React Native 升級新架構踩到的坑」「deeplink 解碼卡頓怎麼修」「用 Go 寫排程怎麼避免重複發文」「怎麼用 MSW 在 App 裡做 API mock」。題目清單放在前端設定檔，方便改。
  - 聊天區：訊息氣泡、「思考中」狀態、確認卡（貼文預覽、發文時間、同意／拒絕按鈕，拒絕可填理由）、草稿卡（點了右邊列表對應的貼文會亮起來）。
  - 貼文列表：依狀態分組，每筆顯示狀態標籤、時間、內容前兩行。點開可以編輯、排程、取消、重試、刪除。
  - 每篇貼文（任何狀態）都有「在 LinkedIn 開啟」按鈕：開新分頁到 LinkedIn 發文框並預先填好內容。預計用 `https://www.linkedin.com/feed/?shareActive=true&text=<URL 編碼內容>`，**這不是官方文件記載的網址，實作第一天要先實測**；不能用就改成「複製內容」並開 `https://www.linkedin.com/feed/`，畫面提示「內容已複製，貼上即可」。
  - 貼文變成 `notified` 時跳出「該發文了」通知，帶「在 LinkedIn 開啟」按鈕。`notified` 的貼文有「我已發出」按鈕，按了變 `posted`。
  - 頂部顯示目前身分與訪客剩餘額度。
- 貼文列表每 10 秒自動更新一次，才看得到 worker 把狀態改成已提醒。

畫面細節（顏色、字體、間距）由實作者決定，乾淨好讀就好。

## 13. 測試與 CI

Go（`go test ./...`）：
- 狀態機：每條合法轉換、每條不合法轉換。
- store：連本機的測試資料庫 `linkedin_post_agent_test`（CI 用 GitHub Actions 的 Postgres 服務），每個測試前清空資料表。
- worker：假 clock＋假 publisher（可設定前 N 次失敗），測成功、重試退避、次數用完、啟動復原、不重複發。
- agent 迴圈：假 Claude 客戶端，測「不需同意的工具直接執行」「需要同意時停下並存檔」「同意後接著跑」「拒絕時回傳 is_error」「回合上限」。
- HTTP：關鍵 handler 的身分檢查與資料隔離（訪客看不到別人的貼文）。

前端：`npm run build`（含型別檢查）與 lint 通過即可，不寫元件測試。

GitHub Actions：push 和 PR 時跑 `go vet`、`go test`、前端 `lint` 和 `build`。

## 14. 部署

- Dockerfile 多階段建置：先 build React，再 build Go（把 React 產物 embed 進去），最後只留一個執行檔。
- Railway：一個服務跑這個 Docker 映像檔，加一個 PostgreSQL。連 GitHub，push 到 main 自動部署。
- 環境變數：`DATABASE_URL`（Railway 自動提供）、`ANTHROPIC_API_KEY`、`OWNER_PASSWORD`、`SESSION_SECRET`、`GLOBAL_DAILY_LIMIT`、`RESEND_API_KEY`、`OWNER_EMAIL`、`MAIL_FROM`、`APP_BASE_URL`（信裡連回 app 用）。
- Emily 需要自己做的：建 Railway、Resend 帳號、填入密鑰、Anthropic Console 設花費上限。Resend 沒驗證網域時只能寄到註冊帳號的信箱，剛好只寄給擁有者，夠用。
- Email 內容：主旨「該發 LinkedIn 了：<貼文第一行>」，內文是完整貼文、「在 LinkedIn 開啟」按鈕、回 app 的連結。純文字＋簡單 HTML 兩版。

## 15. README（作品集門面）

- 一句話介紹＋demo 網址＋操作影片。
- 架構圖（第 5 節）、agent 回合流程（第 10 節）、狀態機（第 8 節）。
- 設計決策：為什麼自己寫 agent 迴圈、怎麼做到「暫停等同意」、怎麼避免重複發文、為什麼前後端包成一個執行檔、為什麼用 `SKIP LOCKED`、訪客怎麼防濫用。
- 本機啟動步驟。

## 16. 時程

| 日期 | 內容 |
|---|---|
| 12/16（三） | Go 骨架、PostgreSQL schema、狀態機、排程 worker、Notifier interface＋測試；實測 LinkedIn 預填網址 |
| 12/17（四） | agent 迴圈、工具、確認流程＋測試 |
| 12/18（五） | HTTP API、身分與額度、EmailNotifier；React 登入頁與主畫面 |
| 12/19（六） | 前端收尾、部署 Railway、CI |
| 12/20（日） | README、錄影片、修 bug |

## 17. 延伸（時間夠才做，依序）

1. **配圖卡片：** Emily 在 Claude Design 設計一張卡片、匯出 HTML，放進 Go 的 `html/template`。發文時填入標題、重點或程式碼，用 headless Chrome（`chromedp`）截成 PNG 當配圖。
2. **聊天回覆串流：** 用 SSE 逐字顯示。

## 18. 我替 Emily 做的決定（可推翻）

- 貼文語言：預設中文，可以寫英文。（Emily 還沒回答這題。）
- 預設題目的確切文字（Emily 可以改成她想展示的主題）。
- 模型用 `claude-opus-5-5`、effort `low`。想更省可以換 `claude-sonnet-5-5`。
- 前後端包成一個 Go 執行檔，部署在 Railway。
- 訪客額度數字：每 session 每天 20 回合、全站每天 300 回合。
- repo 先建成 private，Emily 決定公開時再切換。

## 19. 留給實作的人決定

- 套件命名與目錄細分。
- worker 輪詢間隔與退避參數的確切數字。
- system prompt 的完整文字。
- 前端元件拆法與視覺細節。
