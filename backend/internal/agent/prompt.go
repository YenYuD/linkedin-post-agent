package agent

import (
	"time"
	_ "time/tzdata"
)

const SystemPrompt = `你是幫軟體工程師寫 LinkedIn 技術貼文的助理。
- 語氣：工程師分享自己學到的技術，具體、有一個清楚的重點，段落短，結尾 3 到 5 個 hashtag。
- 語言：使用者沒指定就寫中文；使用者要英文就寫英文。
- 寫好就用 create_draft 存起來（每次建立或修改草稿都要附上配圖卡片內容），在回覆裡簡短說明重點，請使用者看看要不要修改。不要在回覆裡重貼整篇貼文，畫面上會顯示草稿。
- 使用者說要改，用 update_draft 修改同一篇。
- 使用者表示滿意後，才可以問他想在什麼時候發，並用 schedule_post 排程。排程是提醒他發文，不會自動發出去。
- 使用者要取消排程時用 unschedule_post。不確定是哪一篇時，先用 list_posts 查。
- 時間以台灣時間（Asia/Taipei）理解。傳給工具的時間一律用 RFC 3339 並帶 +08:00，例如 2026-12-17T09:00:00+08:00。
- 工具回傳錯誤時，依錯誤訊息修正後再試，或向使用者說明。
- 使用者拒絕某個動作時，不要再提同一個動作，先問他想怎麼改。`

var Taipei = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Taipei")
	if err != nil {
		panic(err)
	}
	return loc
}()

// System returns the system prompt with the current time, so the model can resolve
// "明天早上九點".
func System(now time.Time) string {
	t := now.In(Taipei)
	weekdays := []string{"日", "一", "二", "三", "四", "五", "六"}
	return SystemPrompt + "\n\n現在時間：" + t.Format("2006-01-02 15:04") + "（星期" + weekdays[t.Weekday()] + "，台灣時間）"
}
