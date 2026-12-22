import { api, getToken } from './api.js'

// reportedEvents 记录已上报的展示/划走事件，避免同一批请求内重复上报；
// 卡片卸载重挂后同一 request_id 仍不会重复发送。
export const reportedEvents = new Set()
export function rememberEvent(key) {
  if (reportedEvents.size >= 4096) reportedEvents.delete(reportedEvents.values().next().value)
  reportedEvents.add(key)
}

export function reportEvent(item, scene, eventType, eventId, watchMs = 0, completed = false) {
  const requestId = item.request_id
  if (!requestId || !getToken()) return
  if (eventType === 'play' || eventType === 'complete') rememberEvent(requestId + ':' + item.clip_id + ':played')
  api
    .reportPlayEvent({
      clipId: item.clip_id,
      eventId,
      eventType,
      scene,
      requestId,
      watchMs,
      completed,
    })
    .catch(() => {})
}
