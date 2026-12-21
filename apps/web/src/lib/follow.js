import { api } from './api.js'
import { syncFollowProgress } from './feedProgress.js'

const pending = new Set()
const listeners = new Set()

export function subscribeFollow(listener) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export async function updateFollow(owner, creatorId, active) {
  const key = owner + ':' + creatorId
  if (pending.has(key)) throw new Error('正在更新关注状态，请稍候')
  pending.add(key)
  try {
    const data = await api.follow(creatorId, active)
    syncFollowProgress(owner, creatorId, data.following)
    for (const listener of listeners) listener(owner, creatorId, data.following)
    return data
  } finally {
    pending.delete(key)
  }
}
