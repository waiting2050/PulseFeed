// Skip at most one fully overlapping recommendation page per user action.
// Never truncate a response: the cursor already points beyond every returned ID.
export async function nextFeedPage({ scene, cursor, items, limit, fetchPage, current }) {
  const seen = new Set(items.map(item => item.clip_id))
  const cursors = new Set()
  for (let attempt = 0; attempt < 2; attempt++) {
    cursors.add(cursor)
    const page = await fetchPage({ scene, cursor, limit })
    if (!current()) return null
    const fresh = (page.items || []).filter(item => {
      if (seen.has(item.clip_id)) return false
      seen.add(item.clip_id)
      return true
    })
    const more = Boolean(page.has_more && page.next_cursor && !cursors.has(page.next_cursor))
    if (fresh.length || !more || scene !== 'for-you' || attempt === 1) {
      return { ...page, items: fresh, has_more: more }
    }
    cursor = page.next_cursor
  }
}
