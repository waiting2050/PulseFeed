// MessagesPage.jsx 渲染站内消息列表：按类型展示图标与标签、标题正文、未读态，
// 支持单条点击标记已读与“全部已读”，并同步顶栏未读徽章。
import React, { useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import EmptyState from '../components/EmptyState.jsx'
import ErrorBanner from '../components/ErrorBanner.jsx'
import Icon from '../components/Icon.jsx'
import Spinner from '../components/Spinner.jsx'
import Toast from '../components/Toast.jsx'
import useApi from '../hooks/useApi.js'
import { api } from '../lib/api.js'
import { formatDateTime } from '../lib/format.js'

// KIND_META 覆盖后端四类通知：LIKE / COMMENT / FOLLOW / SYSTEM。
// followed 是旧数据兼容标签，后端读取时已归一化为 FOLLOW，这里保留兜底不影响展示。
const KIND_META = {
  LIKE: { label: '点赞', icon: 'heart' },
  COMMENT: { label: '评论', icon: 'comment' },
  FOLLOW: { label: '关注', icon: 'user' },
  SYSTEM: { label: '系统', icon: 'bell' },
  followed: { label: '关注', icon: 'user' },
}

const FALLBACK_META = { label: '消息', icon: 'mail' }

function messageMeta(kind) {
  return KIND_META[kind] || FALLBACK_META
}

export default function MessagesPage({ unread, onUnreadChange }) {
  const messages = useApi(() => api.messages({ limit: 20 }), [])
  const [items, setItems] = useState([])
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const filter = params.get('filter') || '全部'
  function destination(message) {
    if (['FOLLOW', 'followed'].includes(message.kind) && message.actor_id > 0) return '/users/' + message.actor_id
    if (['LIKE', 'COMMENT'].includes(message.kind) && message.target_id > 0) {
      return '/clip/' + message.target_id + '?from=' + encodeURIComponent('/messages?' + params.toString())
    }
    return ''
  }
  const [loadingMore, setLoadingMore] = useState(false)
  const [cursor, setCursor] = useState('')
  const [marking, setMarking] = useState(false)
  const [markingId, setMarkingId] = useState(0)
  const [feedback, setFeedback] = useState(null)

  useEffect(() => {
    if (!messages.data) return
    setItems(messages.data.items || [])
    setCursor(messages.data.has_more ? messages.data.next_cursor : '')
  }, [messages.data])

  const busy = Boolean(marking || markingId || loadingMore || messages.loading)
  const visible = items.filter(item => filter === '全部' ||
    (filter === '未读' ? !item.read : messageMeta(item.kind).label === filter))

  async function loadMore() {
    if (!cursor || busy) return
    setLoadingMore(true)
    try {
      const page = await api.messages({ limit: 20, cursor })
      setItems(previous => {
        const seen = new Set(previous.map(item => item.id))
        return previous.concat((page.items || []).filter(item => !seen.has(item.id)))
      })
      setCursor(page.has_more ? page.next_cursor : '')
    } catch (err) {
      setFeedback({ text: err.message, tone: 'error' })
    } finally {
      setLoadingMore(false)
    }
  }

  // 以服务端未读数为准刷新顶栏角标，避免本地累加与服务端口径漂移。
  async function refreshUnread() {
    try {
      const data = await api.unread()
      onUnreadChange((data && data.unread) || 0)
    } catch {
      // 未读数刷新失败不阻塞已读操作，下次进入页面会再次同步。
    }
  }

  // 进入消息页时同步服务端未读数，避免顶栏角标与页面提示沿用登录时的旧值。
  useEffect(() => {
    let alive = true
    api
      .unread()
      .then((data) => {
        if (alive) onUnreadChange((data && data.unread) || 0)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [onUnreadChange])

  async function handleMarkRead(message) {
    if (message.read || marking || markingId) return
    setMarkingId(message.id)
    setFeedback(null)
    try {
      await api.markRead([message.id])
      setItems((prev) =>
        prev.map((item) =>
          item.id === message.id
            ? { ...item, read: true, read_at: item.read_at || new Date().toISOString() }
            : item,
        ),
      )
      await refreshUnread()
    } catch (err) {
      setFeedback({ text: err.message, tone: 'error' })
    } finally {
      setMarkingId(0)
    }
  }

  async function handleMarkAllRead() {
    if (busy) return
    setMarking(true)
    setFeedback(null)
    try {
      await api.markAllRead()
      setItems((prev) => prev.map((message) => ({ ...message, read: true })))
      onUnreadChange(0)
      setFeedback({ text: '已全部标记为已读', tone: 'success' })
    } catch (err) {
      setFeedback({ text: err.message, tone: 'error' })
    } finally {
      setMarking(false)
    }
  }

  const showSkeleton = messages.loading && items.length === 0
  const showEmpty = !messages.loading && !messages.error && items.length === 0

  return (
    <section className="pf-list-page pf-inbox" aria-labelledby="pf-messages-title">
      <div className="pf-page-head">
        <div>
          <h1 id="pf-messages-title" className="pf-page-title">
            消息中心
          </h1>
          <p className="pf-page-hint">
            未读 <span className="pf-num">{unread}</span> 条
          </p>
        </div>
        <button
          type="button"
          className="pf-ghost-btn"
          onClick={handleMarkAllRead}
          disabled={busy || unread === 0}
        >
          {marking ? <Spinner label="正在标记已读" /> : null}
          {marking ? '处理中…' : '全部标记已读'}
        </button>
      </div>

      <div className="pf-filters" role="group" aria-label="筛选已加载的消息">
        {['全部', '未读', '点赞', '评论', '关注', '系统'].map(label => (
          <button key={label} type="button" aria-pressed={label === filter}
            onClick={() => setParams({ filter: label }, { replace: true })}>{label}</button>
        ))}
      </div>
      <ErrorBanner message={messages.error} onRetry={messages.retry} />

      {feedback ? (
        <Toast message={feedback.text} tone={feedback.tone} onDismiss={() => setFeedback(null)} />
      ) : null}

      {showSkeleton ? (
        <div className="pf-message-list" aria-busy="true" aria-label="消息加载中">
          {[0, 1, 2].map((key) => (
            <div key={key} className="pf-message pf-message-skeleton">
              <span className="pf-sk-avatar" />
              <span className="pf-sk-line" />
            </div>
          ))}
        </div>
      ) : null}

      {showEmpty ? (
        <EmptyState
          icon="mail"
          title="还没有消息"
          description="当有人关注、点赞或评论你的内容时，消息会出现在这里。"
        />
      ) : null}

      {items.length > 0 && !visible.length && (
        <p className="pf-end">{cursor ? '已加载的消息中没有匹配项，可继续加载。' : '这个分类暂无消息'}</p>
      )}
      {visible.length > 0 ? (
        <ul className="pf-message-list" aria-label="消息列表">
          {visible.map((message) => {
            const meta = messageMeta(message.kind)
            const pending = markingId === message.id
            return (
              <li key={message.id}>
                <button
                  type="button"
                  className={message.read ? 'pf-message' : 'pf-message is-unread'}
                  onClick={() => {
                    const path = destination(message)
                    if (!message.read) void handleMarkRead(message)
                    if (path) navigate(path)
                  }}
                  disabled={busy || (message.read && !destination(message))}
                >
                  <span
                    className={`pf-message-icon is-${String(message.kind || 'system').toLowerCase()}`}
                    aria-hidden="true"
                  >
                    {pending ? <Spinner label="正在标记已读" /> : <Icon name={meta.icon} size={18} />}
                  </span>
                  <span className="pf-message-main">
                    <span className="pf-message-head">
                      <span className="pf-message-type">{meta.label}</span>
                      <span className="pf-message-title">{message.title || meta.label}</span>
                    </span>
                    {message.content ? <span className="pf-message-text">{message.content}</span> : null}
                    <span className="pf-message-time">
                      {formatDateTime(message.created_at)}
                      {message.actor_id > 0 ? ` · 用户 ${message.actor_id}` : ''}
                    </span>
                  </span>
                  {destination(message) && <span className="pf-msg-open" aria-hidden="true">›</span>}
                  {message.read ? null : (
                    <span className="pf-message-unread" aria-label="未读">
                      <span aria-hidden="true" />
                    </span>
                  )}
                </button>
              </li>
            )
          })}
        </ul>
      ) : null}
      {cursor && (
        <div className="pf-load-more">
          <button className="pf-ghost-btn" type="button" disabled={busy} onClick={loadMore}>
            {loadingMore ? '加载中…' : '加载更早的消息'}
          </button>
        </div>
      )}
    </section>
  )
}
