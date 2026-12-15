import { ApiError } from './api'

export function errorText(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case 'session_limit':
        return '今天的試用次數用完了'
      case 'global_limit':
        return '今天的 demo 額度用完了，明天再來'
      case 'awaiting_approval':
        return '請先處理上面的確認卡'
      case 'llm_error':
        return 'AI 暫時沒有回應，請再試一次'
      case 'busy':
        return '上一則訊息還在處理中，請稍等'
      case 'already_decided':
        return '這張確認卡已經處理過了'
      default:
        return err.message
    }
  }
  return '發生錯誤，請再試一次'
}
