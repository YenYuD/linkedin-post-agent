# 系統架構說明（給不寫 Go、不做後端的人）

這份文件說明 LinkedIn 發文助理的後端怎麼運作。讀者只要會用網頁、大概知道前端 React 在做什麼就好，不需要會 Go。

每一節最後的「程式在哪」列出對應的檔案，想看細節的時候可以直接打開。

---

## 1. 整個系統長什麼樣子

使用者打開網頁，網頁跟一個 Go 寫的伺服器溝通。伺服器負責所有「需要保密、需要記住、需要定時做」的事：

- 打 OpenAI 的 API，讓 AI 寫貼文。API key 只放在伺服器上，瀏覽器拿不到。
- 把貼文、對話、登入狀態存進 PostgreSQL 資料庫。
- 每 5 秒檢查一次有沒有貼文到了提醒時間，到了就寄信。
- 用伺服器上的 Chrome 把配圖卡片截成 PNG。

```mermaid
flowchart LR
  B[瀏覽器<br/>React 網頁]
  subgraph S[Railway 上的伺服器]
    G[Go 程式<br/>一個執行檔]
    C[Chrome<br/>截配圖用]
  end
  DB[(PostgreSQL<br/>資料庫)]
  AI[OpenAI API]
  M[Resend<br/>寄信服務]

  B -- 網頁和 /api 請求 --> G
  G --> DB
  G --> AI
  G --> M
  G --> C
```

**重點：前端網頁和後端 API 是同一個程式提供的。** React build 出來的 HTML、JS、CSS 被打包進 Go 程式裡。所以瀏覽器打開的網址和呼叫 API 的網址是同一個網域，不需要處理跨網域（CORS）的問題。

程式在哪：
- 啟動和組裝所有零件：`backend/cmd/server/main.go`
- 把前端打包進來：`backend/internal/web/web.go`

---

## 2. 一次請求從頭到尾

以「使用者在聊天框送出一則訊息」為例。

```mermaid
sequenceDiagram
  participant U as 瀏覽器
  participant H as HTTP 處理函式
  participant A as Agent
  participant AI as OpenAI
  participant DB as 資料庫

  U->>H: POST /api/conversations/{id}/messages<br/>內容：{"text": "幫我寫一篇..."}
  H->>H: 從 cookie 確認你是誰
  H->>A: 交給 Agent 處理
  A->>DB: 扣今天的使用額度
  A->>DB: 把對話狀態改成「處理中」
  A->>AI: 送出對話紀錄和可用的工具
  AI-->>A: 「請幫我呼叫 create_draft」
  A->>DB: 存一篇新草稿
  A->>AI: 「草稿存好了，id 是 xxx」
  AI-->>A: 「我幫你寫好了，重點是...」
  A->>DB: 存對話紀錄，狀態改回「閒置」
  A-->>H: 整理好的對話畫面資料
  H-->>U: JSON 回應
```

前端拿到 JSON 之後，就跟一般 React 一樣更新畫面。

**HTTP 處理函式（handler）是什麼：** 每一個 API 網址都對應一個函式。例如 `GET /api/posts` 對應 `listPosts` 函式，它負責讀請求、呼叫其他模組做事、把結果轉成 JSON 回傳。它本身不做商業邏輯，像前端的 event handler 只負責接事件、呼叫別的函式。

程式在哪：
- 所有 API 網址和對應的函式：`backend/internal/httpapi/server.go`（`New` 函式裡那一串 `HandleFunc`）
- 各個 API 的實作：`backend/internal/httpapi/*_handlers.go`

---

## 3. AI Agent 怎麼運作

這是整個專案最核心的部分。

### 3.1 AI 不會直接改資料庫

AI 只會回覆文字。要讓它「存草稿」「排程」，做法是：

1. 伺服器每次呼叫 OpenAI 時，附上一份**工具清單**，說明有哪些工具、每個工具要什麼參數。
2. AI 判斷需要用工具時，回覆的不是一般文字，而是「我要呼叫 create_draft，參數是 {...}」。
3. 伺服器收到後，**自己執行**這個工具（真的去寫資料庫），再把結果告訴 AI。
4. AI 看到結果，決定要再呼叫工具，還是回覆使用者。

這個「呼叫 AI → 執行工具 → 再呼叫 AI」的循環就叫 **agent 迴圈**。一個回合最多呼叫 AI 10 次，避免無限循環。

五個工具：

| 工具 | 做什麼 | 要不要使用者同意 |
|---|---|---|
| `create_draft` | 存一篇新草稿（含配圖卡片內容） | 不用 |
| `update_draft` | 修改草稿 | 不用 |
| `list_posts` | 查使用者有哪些貼文 | 不用 |
| `schedule_post` | 排程提醒 | **要** |
| `unschedule_post` | 取消排程 | **要** |

### 3.2 為什麼排程要停下來等同意

排程會讓系統在未來寄信，算是「有後果」的動作，所以要使用者按同意。難的地方是：使用者可能過很久才按，甚至關掉分頁明天才回來。

所以 agent 遇到需要同意的工具時，會：

1. 把目前的對話紀錄、還沒送回給 AI 的工具結果，全部存進資料庫。
2. 在 `pending_actions` 資料表新增一筆「待確認」紀錄，畫面上就是確認卡。
3. 把對話狀態改成「等待確認」，**結束這次 HTTP 請求**。

使用者按「同意」時，是一個全新的 HTTP 請求（`POST /api/actions/{id}/approve`）。伺服器從資料庫讀回剛剛存的東西，執行排程，再接著跑 agent 迴圈。

```mermaid
stateDiagram-v2
  [*] --> 閒置
  閒置 --> 處理中: 使用者送訊息
  處理中 --> 閒置: AI 回覆完
  處理中 --> 等待確認: AI 要排程或取消排程
  等待確認 --> 處理中: 使用者按同意或拒絕
```

### 3.3 防止重複和衝突

- **同一個對話同時只能跑一個回合。** 把狀態從「閒置」改成「處理中」時，資料庫指令寫成「只有現在是閒置才改」。兩個請求同時進來，只有一個會成功，另一個會收到「上一則訊息還在處理中」。
- **確認卡只能按一次。** 同樣的寫法：「只有現在是待確認才改成已同意」。連按兩次，第二次會收到「這個動作已經處理過了」。

這種「先檢查狀態再更新」寫在同一個資料庫指令裡的做法，叫做條件式更新。它的好處是檢查和更新之間不會被別的請求插隊。

程式在哪：
- agent 迴圈：`backend/internal/agent/agent.go`（`Send`、`Decide`、`run`）
- 工具的定義和執行：`backend/internal/agent/tools.go`
- 給 AI 的指示（system prompt）：`backend/internal/agent/prompt.go`
- 呼叫 OpenAI：`backend/internal/agent/llm.go`
- 對話和確認卡的存取：`backend/internal/agent/conversation.go`

---

## 4. 資料存在哪裡

全部存在 PostgreSQL，五張表：

| 資料表 | 存什麼 |
|---|---|
| `sessions` | 誰登入了。每個訪客一筆；擁有者每次登入一筆，但都指向同一個固定的 `owner` 身分，所以登出再登入資料還在 |
| `posts` | 貼文：內容、狀態、提醒時間、配圖卡片內容、寄信失敗幾次 |
| `conversations` | 對話紀錄和對話狀態（閒置／處理中／等待確認） |
| `pending_actions` | 確認卡：要做什麼動作、使用者同意了沒 |
| `usage_counters` | 每個人、整個網站今天用了幾次 |

### 貼文的狀態

```mermaid
stateDiagram-v2
  [*] --> 草稿
  草稿 --> 已排程: 排程
  已排程 --> 草稿: 取消排程
  已排程 --> 提醒中: 時間到，系統開始寄信
  提醒中 --> 已提醒: 寄出成功
  提醒中 --> 已排程: 暫時失敗，等一下再試
  提醒中 --> 失敗: 試了 4 次都失敗
  已提醒 --> 已發出: 使用者按「我已發出」
  失敗 --> 已排程: 使用者按重試
```

所有「什麼狀態可以變成什麼狀態」的規則集中寫在一個函式裡，其他地方都要經過它，不會有漏網之魚。

程式在哪：
- 資料表定義：`backend/internal/store/schema.sql`
- 狀態規則：`backend/internal/post/status.go`
- 貼文的讀寫：`backend/internal/post/repo.go`

---

## 5. 提醒是怎麼寄出去的

伺服器啟動後，會在背景跑一個 **worker**：每 5 秒醒來一次，做這些事：

1. 在資料庫找「已排程、而且時間到了」的貼文，把它改成「提醒中」。
2. 擁有者的貼文寄 email，訪客的貼文只在畫面上跳通知（網頁每 10 秒會重新抓一次貼文列表，看到狀態變成「已提醒」就跳通知）。
3. 成功就改成「已提醒」。暫時失敗就等 30 秒、2 分鐘、8 分鐘再試；第 4 次還失敗就改成「失敗」。

**怎麼確保不會重複寄信：**

- **搶貼文時加鎖。** 找到期貼文的資料庫指令有一個 `FOR UPDATE SKIP LOCKED`：一筆貼文被某個 worker 拿走後，別的 worker 會直接跳過它。就算同時跑好幾台伺服器，一篇貼文也只會被處理一次。
- **寄信時附上唯一編號。** 每封信附一個由「貼文 id + 排程時間」組成的編號（idempotency key）。如果因為網路問題重送，Resend 看到同一個編號就不會再寄一次。
- **中斷了不自動重寄。** 如果寄到一半伺服器掛了，那篇會卡在「提醒中」。系統發現卡太久（超過 2 分鐘）就改成「失敗」，請使用者自己確認信箱再按重試。寧可少寄，也不要重複寄。

程式在哪：
- worker：`backend/internal/scheduler/worker.go`
- 寄信：`backend/internal/notify/email.go`
- 「在 LinkedIn 開啟」的網址：`backend/internal/notify/share.go`

---

## 6. 配圖是怎麼產生的

1. AI 呼叫 `create_draft` 時，除了貼文內容，還會一起給卡片內容：標題、2～3 條重點、程式碼、標籤。存在 `posts` 表的 `card` 欄位。
2. 前端要顯示配圖時，請求 `GET /api/posts/{id}/card`。
3. 伺服器把卡片內容填進 HTML 模板（Claude Design 做的那張），交給伺服器上的 Chrome 打開，截成 1200 × 1200 的 PNG 回傳。
4. 截好的圖會暫存在記憶體，貼文沒改過就不重截。

填模板時，所有文字都會經過跳脫處理：就算內容裡有 `<script>`，也只會被當成文字畫在圖上，不會被執行。

提醒信裡的「下載配圖」連結不用登入就能打開，因為網址裡帶了一段**簽章**：伺服器用只有自己知道的密鑰，對「貼文 id + 到期時間」算出一串字。有人改了網址裡的任何一個字，簽章就對不上，伺服器會回 404。

程式在哪：
- 模板：`backend/internal/card/card.html.tmpl`
- 檢查長度限制、填模板：`backend/internal/card/card.go`
- 用 Chrome 截圖：`backend/internal/card/render.go`
- 簽章：`backend/internal/card/sign.go`

---

## 7. 登入和使用額度

**登入狀態存在 cookie。** 登入成功後，伺服器在資料庫新增一筆 session，把 session id 加上簽章放進 cookie。之後每個請求，伺服器先檢查 cookie 的簽章，再去資料庫找這個 session 是誰。

cookie 設了 `HttpOnly`，網頁上的 JavaScript 讀不到它，就算網頁被注入惡意程式也偷不走。

**訪客限制：**
- 每人每天 20 次、全站每天 300 次，以台灣時間換日。送訊息、同意和拒絕都會讓 AI 回覆，所以都算一次。
- 同一個 IP 每天最多建立 8 個訪客身分。
- 擁有者密碼登入，同一個 IP 每分鐘最多試 5 次。
- 訪客只看得到自己的資料：每個查詢都帶著「是誰」的條件。拿別人的貼文 id 來問，一律回 404，看不出那篇存不存在。
- 訪客資料 24 小時後自動刪除。

程式在哪：
- session 和 cookie：`backend/internal/auth/session.go`
- 登入限速：`backend/internal/auth/ratelimit.go`
- 每日額度：`backend/internal/usage/usage.go`

---

## 8. 部署

1. `Dockerfile` 描述怎麼做出一個可以執行的映像檔，分三步：
   - 用 Node build React 前端
   - 用 Go 編譯後端，把前端檔案包進去，產出一個執行檔
   - 準備一個裝了 Chrome 和中文字型的乾淨 Linux 環境，只放那個執行檔進去
2. `railway up` 把程式碼上傳到 Railway，Railway 照著 Dockerfile 建出映像檔並啟動。
3. Railway 每隔一段時間打 `/healthz`，回 `{"ok":true}` 就代表伺服器活著。
4. 密碼、API key 這些設定放在 Railway 的環境變數，不放在程式碼裡。

每次推 commit 到 GitHub，GitHub Actions 會自動跑一輪檢查：後端測試、前端 lint 和 build、Docker build。

程式在哪：`Dockerfile`、`railway.json`、`.github/workflows/ci.yml`

---

## 9. 名詞對照

| 名詞 | 意思 |
|---|---|
| handler | 處理某一個 API 網址的函式 |
| middleware | 在 handler 之前先跑的函式，這裡用來檢查登入 |
| session | 伺服器記住「這個瀏覽器是誰」的一筆紀錄 |
| worker | 在背景定時執行的程式 |
| repo（repository） | 專門負責讀寫某一張資料表的程式 |
| transaction | 一組資料庫指令，要嘛全部成功，要嘛全部不算 |
| 條件式更新 | 「狀態是 A 才改成 B」寫在同一個資料庫指令裡，避免兩個請求同時改到 |
| idempotency key | 唯一編號，讓同一個請求重送時對方知道已經處理過 |
| HMAC 簽章 | 用密鑰對一段文字算出的一串字，用來證明內容沒被改過 |
| context | Go 用來傳遞「這件事最多做多久、要不要中途取消」的參數 |
| embed | 把檔案（這裡是前端 build 結果）包進 Go 執行檔裡 |
| headless Chrome | 沒有視窗的 Chrome，用程式控制它開網頁、截圖 |

---

## 10. 程式碼地圖

```
backend/
  cmd/server/main.go     啟動：讀設定、連資料庫、組裝零件、啟動 worker 和網頁伺服器
  internal/
    agent/               AI agent：呼叫 OpenAI、工具、agent 迴圈、system prompt
    post/                貼文：狀態規則、資料庫讀寫
    scheduler/           背景 worker：找到期貼文、寄提醒、失敗重試
    notify/              寄信、LinkedIn 預填網址
    card/                配圖：模板、截圖、簽章連結
    auth/                登入、session、cookie、登入限速
    usage/               每日使用額度
    httpapi/             所有 API 網址和 handler
    store/               連資料庫、資料表定義
    web/                 提供打包進來的前端檔案
    config/              讀環境變數
frontend/src/
  pages/                 登入頁、主畫面
  components/            聊天、確認卡、貼文列表、貼文視窗、配圖
  lib/                   呼叫 API、型別、時間格式
```

每個資料夾旁邊都有 `*_test.go` 測試檔，可以從測試看出那個模組「應該要做到什麼」，通常比讀實作容易懂。
