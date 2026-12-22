// 仅在当前页面会话内保留，不写入磁盘。注销时连同账号缓存清除。
const memory = new Map()
export function recall(key) { return memory.get(key) }
export function remember(key, value) {
  memory.delete(key)
  if (!value) return
  if (memory.size >= 300) memory.delete(memory.keys().next().value)
  memory.set(key, value)
}
export function clearReading() { memory.clear() }
