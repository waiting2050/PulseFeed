// PUT/DELETE express the desired state. Only one write for a clip + action
// may be in flight. The user can still toggle either control immediately.
export function createActionQueue(send, patch, reportError, onSettled = () => {}) {
  const pending = new Map()

  async function drain(key, id, kind, field, count, entry) {
    while (pending.get(key) === entry) {
      const wanted = entry.wanted
      try {
        const data = await send(kind, id, wanted)
        entry.confirmed = { [field]: data.active, [count]: data[count] }
      } catch (error) {
        if (pending.get(key) !== entry) return
        // A failed earlier write may have reached the server. If the user
        // changed their mind, send the new intent even on a timeout.
        if (wanted === entry.wanted) reportError(error.message)
      }
      if (pending.get(key) !== entry) return
      if (wanted !== entry.wanted) continue
      pending.delete(key)
      patch(id, entry.confirmed)
      onSettled(id, entry.confirmed)
    }
  }

  function toggle(item, kind) {
    const id = item.clip_id
    const key = id + ':' + kind
    const field = kind === 'like' ? 'liked' : 'saved'
    const count = kind + '_count'
    const current = pending.get(key)
    const entry = current || {
      confirmed: { [field]: Boolean(item[field]), [count]: Number(item[count]) || 0 },
      wanted: Boolean(item[field]),
    }
    entry.wanted = !entry.wanted
    pending.set(key, entry)
    const delta = Number(entry.wanted) - Number(entry.confirmed[field])
    patch(id, { [field]: entry.wanted, [count]: Math.max(0, entry.confirmed[count] + delta) })
    if (!current) entry.done = drain(key, id, kind, field, count, entry)
    return entry.done
  }

  return { toggle, clear: () => pending.clear(), busy: () => pending.size > 0 }
}
