// DetailSheet.jsx 渲染内容详情弹层/移动端 Sheet：封面与播放、操作栏、评论列表与提交。
import { swipeStep } from '../lib/swipe.js'
import React, { useCallback, useEffect, useRef, useState } from 'react'
import Icon from './Icon.jsx'
import Avatar from './Avatar.jsx'
import ClipCover from './ClipCover.jsx'
import Spinner from './Spinner.jsx'
import VideoPlayer from './VideoPlayer.jsx'
import useApi from '../hooks/useApi.js'
import { api, newClientId } from '../lib/api.js'
import { formatCount, formatTime } from '../lib/format.js'

export default function DetailSheet({ item, drafts, onClose, onLike, onSave, onCommentAdded, viewerId = 0, onCreator, onFollow,
  index = -1, total = 0, onStep, onContinue, loadingMore, pageFailed }) {
  const creator = item.creator || null
  const creatorId = (creator && creator.user_id) || item.creator_id
  const creatorName = (creator && creator.nickname) || `创作者 ${item.creator_id}`
  const canFollow = Boolean(creator && creatorId && creatorId !== viewerId && onFollow)
  const dialogRef = useRef(null)
  const touchStart = useRef(null)

  function beginSwipe(event) {
    touchStart.current = null
    if (event.touches.length !== 1 || window.innerWidth >= 1000 ||
        event.target.closest('input,button:not(.pf-player-center),a,[role="slider"]')) return
    const touch = event.touches[0]
    const rect = event.currentTarget.getBoundingClientRect()
    // Reserve the bottom strip for playback controls.
    if (touch.clientY < rect.bottom - 64) {
      touchStart.current = { x: touch.clientX, y: touch.clientY, at: event.timeStamp }
    }
  }

  function endSwipe(event) {
    const start = touchStart.current
    touchStart.current = null
    if (!start || event.touches.length || event.changedTouches.length !== 1) return
    const touch = event.changedTouches[0]
    const direction = swipeStep(touch.clientX - start.x, touch.clientY - start.y, event.timeStamp - start.at)
    if (direction) step(direction)
  }

  const wheelLock = useRef(0)
  const [retryClip, setRetryClip] = useState(null)
  const [mediaError, setMediaError] = useState('')
  const [savedDraft] = useState(() => drafts.get(item.clip_id))
  const [draft, setDraft] = useState(savedDraft?.text || '')
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const [added, setAdded] = useState([])
  const [replyTarget, setReplyTarget] = useState(savedDraft?.target || null)
  const [openThread, setOpenThread] = useState(null)
  const [postedReplies, setPostedReplies] = useState({})
  const commentInputRef = useRef(null)
  // 评论幂等键按「一次提交意图」复用：内容不变的重试沿用同一个 key，成功后清空。
  const commentKeyRef = useRef(savedDraft?.intent || { key: '', content: '' })

  const comments = useCommentPages(item.clip_id)

  const [waiting, setWaiting] = useState(false)
  const atEnd = index === total - 1
  const canContinue = atEnd && onContinue
  // 在预取完成前滑到边界，只排队一次。关闭、换片或编辑评论即取消跳转。
  useEffect(() => {
    if (!waiting || loadingMore) return
    setWaiting(false)
    if (!atEnd && !submitting && !draft.trim()) onStep(1)
  }, [waiting, loadingMore, atEnd, submitting, draft, onStep])

  function step(direction) {
    if (!onStep || index < 0 || submitting || index + direction < 0 || (index + direction >= total && !canContinue)) return
    if (direction > 0 && canContinue) {
      setWaiting(!draft.trim())
      if (!loadingMore) onContinue()
      return
    }
    onStep(direction)
  }

  function handleShortcut(event) {
    if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey ||
        event.target.closest('textarea,input,select,[contenteditable]')) return
    if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
      if (!onStep || index < 0 || event.target.closest('.pf-comment-scroll')) return
      event.preventDefault()
      if (!event.repeat) step(event.key === 'ArrowUp' ? -1 : 1)
    } else if (event.code === 'Space' && event.target === dialogRef.current) {
      event.preventDefault()
      if (!event.repeat) dialogRef.current.querySelector('video')?.click()
    }
  }

  // DetailSheet is keyed by clip. Keep the target and retry key with the text.
  useEffect(() => {
    if (!draft.trim()) drafts.delete(item.clip_id)
    else drafts.set(item.clip_id, { text: draft, target: replyTarget, intent: commentKeyRef.current })
  }, [drafts, item.clip_id, draft, replyTarget, submitting])

  // 打开时锁定页面滚动、把焦点移入弹层，Esc 关闭并把焦点还给触发元素。
  useEffect(() => {
    const opener = document.activeElement
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    wheelLock.current = performance.now() + 650
    dialogRef.current?.focus()

    function handleKey(event) {
      if (event.key === 'Escape') {
        event.preventDefault()
        onClose()
        return
      }
      if (event.key !== 'Tab' || !dialogRef.current) return
      const focusable = dialogRef.current.querySelectorAll(
        'button:enabled, input:enabled, textarea:enabled, select:enabled, a[href], [tabindex]:not([tabindex="-1"])',
      )
      if (focusable.length === 0) return
      const first = focusable[0]
      const last = focusable[focusable.length - 1]
      if (event.shiftKey && (document.activeElement === first || document.activeElement === dialogRef.current)) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault()
        first.focus()
      }
    }

    document.addEventListener('keydown', handleKey)
    return () => {
      document.removeEventListener('keydown', handleKey)
      document.body.style.overflow = previousOverflow
      if (opener && typeof opener.focus === 'function') opener.focus({ preventScroll: true })
    }
  }, [onClose])

  const handleSubmit = useCallback(
    async (event) => {
      event.preventDefault()
      const content = draft.trim()
      if (!content || submitting) return
      const targetId = replyTarget?.id
      const pending = commentKeyRef.current
      if (!pending.key || pending.content !== content || pending.targetId !== targetId) {
        commentKeyRef.current = { key: newClientId('pf'), content, targetId }
      }
      setSubmitting(true)
      setSubmitError('')
      try {
        const intent = commentKeyRef.current
        const created = await api.createComment(item.clip_id, content, commentKeyRef.current.key, targetId)
        if (drafts.get(item.clip_id)?.intent === intent) drafts.delete(item.clip_id)
        commentKeyRef.current = { key: '', content: '' }
        if (created.root_comment_id) {
          setPostedReplies((prev) => ({ ...prev, [created.root_comment_id]: created.id }))
          setOpenThread(created.root_comment_id)
        } else {
          setAdded((prev) => [created, ...prev])
        }
        setReplyTarget(null)
        setDraft('')
        onCommentAdded(item.clip_id, created.comment_count)
      } catch (err) {
        setSubmitError(err.message)
      } finally {
        setSubmitting(false)
      }
    },
    [draft, submitting, item.clip_id, onCommentAdded, replyTarget, drafts],
  )

  const commentItems = mergeComments(added, comments.data?.items || [])
  const title = item.title || '未命名内容'

  function startReply(comment) {
    setReplyTarget(comment)
    setSubmitError('')
    commentInputRef.current?.focus()
  }

  return (
    <div className="pf-sheet-backdrop" onMouseDown={(event) => event.target === event.currentTarget && onClose()}>
      <div
        ref={dialogRef}
          tabIndex={-1}
          onKeyDown={handleShortcut}
        className="pf-sheet"
        role="dialog"
        aria-modal="true"
        aria-labelledby="pf-sheet-title"
      >
        <div className="pf-sheet-head">
          <span className="pf-sheet-eyebrow">作品详情</span>
          {index >= 0 && (total > 1 || canContinue) && (
            <div className="pf-step">
              <span role="status">{canContinue && loadingMore ? '加载中…' :
                canContinue && pageFailed ? '点击 ↓ 重试' : (index + 1) + ' / ' + total}</span>
              {[-1, 1].map(direction => (
                <button key={direction} type="button" className="pf-icon-btn"
                  disabled={submitting || index + direction < 0 || (index + direction >= total && !canContinue)}
                  aria-label={direction < 0 ? '上一条' : '下一条'}
                  title={direction < 0 ? '上一条 ↑' : '下一条 ↓'}
                  onClick={() => step(direction)}>
                  <Icon name={direction < 0 ? 'up' : 'down'} size={18} />
                </button>
              ))}
            </div>
          )}
          <button type="button" className="pf-icon-btn" onClick={onClose} aria-label="关闭详情">
            <Icon name="close" size={20} />
          </button>
        </div>

        <div className="pf-sheet-body">
          <div className="pf-sheet-media"
            onTouchStart={beginSwipe}
            onTouchCancel={() => { touchStart.current = null }}
            onTouchEnd={endSwipe}
            onWheel={event => {
              if (event.ctrlKey || event.deltaMode !== 0 || Math.abs(event.deltaY) < 45 ||
                  window.innerWidth < 1000 || draft || performance.now() < wheelLock.current) return
              wheelLock.current = performance.now() + 750
              step(Math.sign(event.deltaY))
            }}>
            <ClipCover clipId={item.clip_id} title={title} coverUrl={item.cover_url}>
              {item.video_url && !mediaError ? (
                <VideoPlayer
                  clipId={item.clip_id}
                  src={item.video_url}
                  poster={item.cover_url}
                  title={title}
                  variant="sheet"
                  autoPlay={retryClip === item.clip_id}
                  onError={() => setMediaError('视频暂时无法播放')}
                />
              ) : null}
            </ClipCover>
            {mediaError ? (
              <div className="pf-media-retry">
                <span role="status">{mediaError}</span>
                <button type="button" onClick={() => {
                  setRetryClip(item.clip_id)
                  setMediaError('')
                  dialogRef.current?.focus()
                }}>重新播放</button>
              </div>
            ) : null}
          </div>

          <div className="pf-sheet-info">
            <h2 id="pf-sheet-title" className="pf-sheet-title">
              {title}
            </h2>
            {item.description ? <p className="pf-sheet-desc">{item.description}</p> : null}
            <div className="pf-creator">
              <Avatar name={creatorName} src={creator && creator.avatar_url} size="sm" />
              {onCreator ? (
                <button
                  type="button"
                  className="pf-creator-name pf-creator-link"
                  onClick={() => onCreator(creatorId)}
                  aria-label={`查看作者主页：${creatorName}`}
                >
                  {creatorName}
                </button>
              ) : (
                <span className="pf-creator-name">{creatorName}</span>
              )}
              {canFollow ? (
                <button
                  type="button"
                  className="pf-follow-btn pf-follow-btn-sm"
                  aria-pressed={Boolean(creator.following)}
                  onClick={() => onFollow(item)}
                  aria-label={`${creator.following ? '取消关注' : '关注'}${creatorName}`}
                >
                  {creator.following ? '已关注' : '关注'}
                </button>
              ) : null}
              <span className="pf-creator-time">{formatTime(item.published_at)}</span>
            </div>

            <div className="pf-actions pf-sheet-actions">
              <button
                type="button"
                className="pf-act"
                data-kind="like"
                aria-pressed={Boolean(item.liked)}
                aria-label={`点赞，当前 ${item.like_count} 次`}
                onClick={() => onLike(item)}
              >
                <Icon name="heart" size={20} filled={Boolean(item.liked)} className="pf-act-icon" />
                <span className="pf-act-count">{formatCount(item.like_count)}</span>
              </button>
              <button
                type="button"
                className="pf-act"
                data-kind="save"
                aria-pressed={Boolean(item.saved)}
                aria-label={`收藏，当前 ${item.save_count} 次`}
                onClick={() => onSave(item)}
              >
                <Icon name="bookmark" size={20} filled={Boolean(item.saved)} className="pf-act-icon" />
                <span className="pf-act-count">{formatCount(item.save_count)}</span>
              </button>
              <span className="pf-act" data-kind="play" role="text" aria-label={`播放 ${item.play_count} 次`}>
                <Icon name="play" size={20} className="pf-act-icon" />
                <span className="pf-act-count">{formatCount(item.play_count)}</span>
              </span>
            </div>

            <section className="pf-comment-section" aria-labelledby="pf-comment-heading">
              <div className="pf-comment-section-head">
                <h3 id="pf-comment-heading">评论</h3>
                <span className="pf-num">{formatCount(item.comment_count)}</span>
              </div>

              <div className="pf-comment-scroll">
                {comments.loading ? (
                  <p className="pf-comment-empty" role="status">
                    评论加载中…
                  </p>
                ) : null}
                {comments.error ? (
                  <div className="pf-comment-error" role="alert">
                    <span>{comments.error}</span>
                    <button type="button" className="pf-error-retry" onClick={comments.retry}>
                      重试
                    </button>
                  </div>
                ) : null}
                {!comments.loading && !comments.error && commentItems.length === 0 ? (
                  <p className="pf-comment-empty">还没有评论，来写第一条。</p>
                ) : null}
                {commentItems.length > 0 ? (
                  <ul className="pf-comment-list">
                    {commentItems.map((comment) => (
                      <li key={comment.id} className="pf-comment-item">
                        <CommentBody comment={comment} onReply={startReply} disabled={submitting} />
                        {!openThread || openThread !== comment.id ? (
                          (comment.reply_count > 0 || postedReplies[comment.id]) && (
                            <button type="button" className="pf-comment-action" onClick={() => setOpenThread(comment.id)}>
                              展开回复
                            </button>
                          )
                        ) : (
                          <>
                            <button type="button" className="pf-comment-action" onClick={() => setOpenThread(null)}>
                              收起回复
                            </button>
                            <CommentReplies
                              key={`${item.clip_id}:${comment.id}:${postedReplies[comment.id] || 0}`}
                              clipId={item.clip_id}
                              rootId={comment.id}
                              onReply={startReply}
                              disabled={submitting}
                            />
                          </>
                        )}
                      </li>
                    ))}
                  </ul>
                ) : null}
                <MoreComments pages={comments} label="更多评论" />
              </div>

              {replyTarget ? (
                <div className="pf-comment-reply-target">
                  回复 {commentAuthor(replyTarget)}
                  <button type="button" className="pf-comment-action" disabled={submitting} onClick={() => setReplyTarget(null)}>
                    取消
                  </button>
                </div>
              ) : null}
              <form className="pf-comment-form" onSubmit={handleSubmit}>
                <label className="pf-sr-only" htmlFor="pf-comment-input">
                  评论内容
                </label>
                <input
                  ref={commentInputRef}
                  id="pf-comment-input"
                  className="pf-comment-input"
                  value={draft}
                  onChange={(event) => setDraft(event.target.value)}
                  placeholder={replyTarget ? '写下你的回复' : '写下你的评论'}
                  maxLength={1000}
                  disabled={submitting}
                />
                <button type="submit" className="pf-primary-btn" disabled={submitting || !draft.trim()}>
                  {submitting ? <Spinner label="正在发送评论" /> : null}
                  {submitting ? '发送中…' : '发送'}
                </button>
              </form>
              {submitError ? (
                <p className="pf-note error" role="alert">
                  {submitError}
                </p>
              ) : null}
            </section>
          </div>
        </div>
      </div>
    </div>
  )
}

function mergeComments(first, second) {
  const seen = new Set()
  return [...first, ...second].filter((comment) => {
    if (seen.has(comment.id)) return false
    seen.add(comment.id)
    return true
  })
}

function commentAuthor(comment) {
  return comment.user_nickname || `用户 ${comment.user_id}`
}

function CommentBody({ comment, onReply, disabled }) {
  const showRecipient = comment.reply_to_comment_id && comment.reply_to_comment_id !== comment.root_comment_id
  return (
    <>
      <span className="pf-comment-author">{commentAuthor(comment)}</span>
      <span className="pf-comment-time">{formatTime(comment.created_at)}</span>
      <span className="pf-comment-text">
        {showRecipient ? (
          <span className="pf-comment-recipient">回复 @{comment.reply_to_nickname || `用户 ${comment.reply_to_user_id}`}：</span>
        ) : null}
        {comment.content}
      </span>
      <button type="button" className="pf-comment-action" disabled={disabled} onClick={() => onReply(comment)}>
        回复
      </button>
    </>
  )
}

function useCommentPages(clipId, rootId) {
  const replies = useApi(() => api.comments(clipId, { limit: 20, rootCommentId: rootId }), [clipId, rootId])
  const seenCursors = useRef(new Set())
  const pending = useRef(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [moreError, setMoreError] = useState('')

  async function loadMore() {
    const cursor = replies.data?.next_cursor
    if (pending.current || !cursor || !replies.data.has_more) return
    pending.current = true
    setLoadingMore(true)
    setMoreError('')
    try {
      const page = await api.comments(clipId, { rootCommentId: rootId, cursor, limit: 20 })
      seenCursors.current.add(cursor)
      const more = page.has_more && page.next_cursor && !seenCursors.current.has(page.next_cursor)
      replies.setData(prev => ({ ...page, has_more: Boolean(more), items: mergeComments(prev.items || [], page.items || []) }))
    } catch (err) {
      setMoreError(err.message)
    } finally {
      pending.current = false
      setLoadingMore(false)
    }
  }

  return { ...replies, loadMore, loadingMore, moreError }
}

function MoreComments({ pages, label }) {
  if (!pages.data?.has_more || !pages.data.next_cursor) return null
  return (
    <div className="pf-comment-more">
      {pages.moreError && <span role="alert">{pages.moreError}</span>}
      <button type="button" className="pf-comment-action" disabled={pages.loadingMore} onClick={pages.loadMore}>
        {pages.loadingMore ? '加载中…' : pages.moreError ? '重试加载' : label}
      </button>
    </div>
  )
}

function CommentReplies({ clipId, rootId, onReply, disabled }) {
  const replies = useCommentPages(clipId, rootId)
  return (
    <div className="pf-comment-thread">
      {replies.loading ? <p className="pf-comment-empty" role="status">回复加载中…</p> : null}
      {replies.error ? (
        <div className="pf-comment-error" role="alert">
          <span>{replies.error}</span>
          <button type="button" className="pf-error-retry" onClick={replies.retry}>重试</button>
        </div>
      ) : null}
      {replies.data?.items.length ? (
        <ul className="pf-comment-list">
          {replies.data.items.map((comment) => (
            <li key={comment.id} className="pf-comment-item">
              <CommentBody comment={comment} onReply={onReply} disabled={disabled} />
            </li>
          ))}
        </ul>
      ) : null}
      <MoreComments pages={replies} label="更多回复" />
    </div>
  )
}
