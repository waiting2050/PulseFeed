import { api } from './api.js'
import { recall, remember } from './reading.js'

// Keep large lists out of browser history. Browser back restores only this entry.
export function libraryKey(owner, key) { return 'library:' + owner + ':' + key }

export function saveLibrary(key, list) {
  const recent = (recall('library-keys') || []).filter(id => id !== key)
  if (recent.length >= 4) remember(recent.shift(), null)
  remember('library-keys', [...recent, key])
  remember(key, list)
}

export function readLibrary({ kind, q, userId, days }, cursor = '') {
  if (kind !== 'posts') return api.collection(kind, q, cursor, days)
  const options = { limit: 12, cursor }
  return userId ? api.userClips(userId, options) : api.myClips(options)
}
