import { libraryKey, readLibrary } from '../lib/library.js'
import { recall } from '../lib/reading.js'
import { subscribeFollow, updateFollow } from '../lib/follow.js'
// FeedPage.jsx 组织场景切换、栅格、骨架屏、空态/错误态、分页与详情弹层。
// 场景与详情都由 URL 驱动：/feed?scene=hot 直达场景，/clip/:clipId?from=... 直达详情弹层。
// 各场景的时间线进度（items/cursor/hasMore）持久化到 sessionStorage：重新进入、刷新或
// 从详情返回时优先恢复，不再重复请求第一页；游标被服务端判无效时清掉坏数据回到首屏。
import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { useLocation, useMatch, useNavigate } from 'react-router-dom'
import { createActionQueue } from '../lib/actionQueue.js'
import { nextFeedPage } from '../lib/nextFeedPage.js'
import Icon from '../components/Icon.jsx'
import SceneTabs from '../components/SceneTabs.jsx'
import ClipCard from '../components/ClipCard.jsx'
import SkeletonCard from '../components/SkeletonCard.jsx'
import EmptyState from '../components/EmptyState.jsx'
import ErrorBanner from '../components/ErrorBanner.jsx'
import DetailSheet from '../components/DetailSheet.jsx'
import Spinner from '../components/Spinner.jsx'
import Toast from '../components/Toast.jsx'
import useMediaPrefetch from '../hooks/useMediaPrefetch.js'
import { ApiError, api, newClientId } from '../lib/api.js'
import { syncClipProgress, loadFeedOffset, saveFeedOffset, clearFeedProgress, loadFeedProgress, saveFeedProgress } from '../lib/feedProgress.js'

const SCENES = [
  { key: 'latest', label: '最新' },
  { key: 'hot', label: '热门' },
  { key: 'following', label: '关注' },
  { key: 'for-you', label: '推荐' },
]

const SCENE_HINTS = {
  latest: '按发布时间倒序',
  hot: '按热度排序',
  following: '来自你关注的创作者',
  'for-you': '按兴趣推荐',
}

const EMPTY_SCENES = {
  latest: ['还没有作品', '发布一条短视频，开启第一场放映。', '发布作品', 'upload'],
  following: ['关注流暂时为空', '在最新作品中关注感兴趣的作者，他们的新作品会出现在这里。', '发现作者', 'user'],
  hot: ['热榜还在等待互动', '先看看最近发布的作品吧。', '浏览最新', 'pulse'],
  'for-you': ['暂时没有更多推荐', '去最新页看看，播放感兴趣的内容可以帮助改进推荐。', '浏览最新', 'spark'],
}

const SCENE_KEYS = SCENES.map((entry) => entry.key)
const DEFAULT_SCENE = 'latest'
// PAGE_SIZE 是首屏与续页统一的页大小。
const PAGE_SIZE = 10

// readScene 校验 URL 里的场景取值，非法值回落到默认场景。
function readScene(search) {
  const value = new URLSearchParams(search).get('scene')
  return SCENE_KEYS.includes(value) ? value : DEFAULT_SCENE
}

// readFrom 只接受站内绝对路径，并从中解析来源路径与来源场景。
function readFrom(raw) {
  if (!raw || !raw.startsWith('/') || raw.startsWith('//')) return null
  const queryIndex = raw.indexOf('?')
  return {
    path: raw,
    scene: readScene(queryIndex === -1 ? '' : raw.slice(queryIndex)),
  }
}

export default function FeedPage({ onGoPublish, me, onOpenUser, feedOwner }) {
  const navigate = useNavigate()
  const location = useLocation()
  const clipMatch = useMatch('/clip/:clipId')
  const clipId = clipMatch ? clipMatch.params.clipId : null

  // 详情路由下场景从 from 还原，保证弹层背后的列表与打开前一致。
  const from = readFrom(new URLSearchParams(location.search).get('from'))
  const scene = clipId ? (from ? from.scene : DEFAULT_SCENE) : readScene(location.search)
  const backPath = from ? from.path : `/feed?scene=${scene}`

  const [library] = useState(() => clipId && location.state?.feedOwner === feedOwner && location.state.key
    ? recall(libraryKey(feedOwner, location.state.key)) : null)
  const [continuous, setContinuous] = useState(false)
  const [cinema, setCinema] = useState(false)
  useEffect(() => {
    if (!clipId) {
      setCinema(false)
      setContinuous(false)
    }
  }, [clipId])

  const [wide, setWide] = useState(() => {
    try { return localStorage.getItem('pulsefeed.layout') !== 'grid' } catch { return true }
  })
  function switchLayout() {
    setWide(!wide)
    try { localStorage.setItem('pulsefeed.layout', wide ? 'grid' : 'wide') } catch { /* 本次仍可切换 */ }
  }
  const [items, setItems] = useState([])
  const [cursor, setCursor] = useState('')
  const [hasMore, setHasMore] = useState(false)
  const [loadingFirst, setLoadingFirst] = useState(true)
  const [firstError, setFirstError] = useState('')
  const pendingPage = useRef(null)
  const prefetchedLength = useRef(0)
  const restoreY = useRef(0)
  const [pageFailed, setPageFailed] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [actionError, setActionError] = useState('')
  const [deepItem, setDeepItem] = useState(null)
  const [deepError, setDeepError] = useState('')
  const [playingId, setPlayingId] = useState(null)
  // 每次 Feed 请求生成一个 request_id，同批返回的卡片共用，供展示/播放事件按批关联。
  const requestIdRef = useRef(newClientId('feed'))
  // 首屏请求序号：场景切换后必须丢弃上一场景在途的首屏响应。
  const firstSeqRef = useRef(0)
  // 当前场景：异步续页返回时用它判断是否已经切走场景。
  const sceneRef = useRef(scene)
  // itemsScene 标记当前列表属于哪个场景，避免场景切换的过渡帧把旧列表写进新场景的持久化键。
  const [itemsScene, setItemsScene] = useState(scene)

  // loadFirstPage 拉取场景首屏；成功写入列表与游标，失败保留错误供 ErrorBanner 重试。
  const loadFirstPage = useCallback(async (targetScene) => {
    const seq = ++firstSeqRef.current
    prefetchedLength.current = 0
    restoreY.current = 0
    setPageFailed(false)
    setLoadingMore(false)
    setLoadingFirst(true)
    setFirstError('')
    try {
      const data = await api.feed({ scene: targetScene, limit: PAGE_SIZE })
      if (seq !== firstSeqRef.current) return
      const requestId = newClientId('feed')
      requestIdRef.current = requestId
      const nextItems = (data.items || []).map((item) => ({ ...item, request_id: requestId }))
      setItemsScene(targetScene)
      setItems(nextItems)
      setCursor(data.next_cursor || '')
      setHasMore(Boolean(data.has_more))
      // 空首屏不落盘，避免下次恢复时把「没有内容」固化；该场景的旧进度一并清掉。
      if (nextItems.length === 0) clearFeedProgress(feedOwner, targetScene)
    } catch (err) {
      if (seq !== firstSeqRef.current) return
      setFirstError(err && err.message ? err.message : '请求失败')
    } finally {
      if (seq === firstSeqRef.current) setLoadingFirst(false)
    }
  }, [feedOwner])

  // 进入/切换场景：优先恢复该场景的持久化进度，恢复成功就不再请求第一页。
  useLayoutEffect(() => {
    if (library) {
      const { page } = library
      setItems(page.items.map(item => ({ ...item, request_id: requestIdRef.current })))
      setCursor(page.next_cursor || '')
      setHasMore(Boolean(page.has_more && page.next_cursor))
      setLoadingFirst(false)
      return
    }
    sceneRef.current = scene
    prefetchedLength.current = 0
    setPageFailed(false)
    firstSeqRef.current += 1 // 丢弃上一场景在途的首屏请求
    setPlayingId(null)
    setLoadingMore(false)
    const saved = loadFeedProgress(feedOwner, scene)
    restoreY.current = saved ? loadFeedOffset(feedOwner, scene) : 0
    if (saved) {
      const requestId = newClientId('feed')
      requestIdRef.current = requestId
      setItemsScene(scene)
      setItems(saved.items.map((item) => ({ ...item, request_id: requestId })))
      setCursor(saved.cursor)
      setHasMore(saved.hasMore)
      setLoadingFirst(false)
      setFirstError('')
      return
    }
    requestIdRef.current = newClientId('feed')
    setItemsScene(scene)
    setItems([])
    setCursor('')
    setHasMore(false)
    loadFirstPage(scene)
  }, [scene, loadFirstPage])

  useLayoutEffect(() => {
    if (library || itemsScene !== scene || loadingFirst) return
    window.scrollTo(0, restoreY.current)
    let leaving = false
    let frame = 0
    const remember = () => {
      if (!leaving && !document.hidden) restoreY.current = window.scrollY
    }
    const persist = () => saveFeedOffset(feedOwner, scene, restoreY.current)
    window.addEventListener('scroll', remember, { passive: true })
    // 卸载时卡片高度可能缩小，浏览器自动修正的坐标不代表用户最后看到的位置。
    const capture = () => {
      remember()
      leaving = true
      // 如果其他组件取消了导航，下一帧继续记录。
      frame = window.requestAnimationFrame(() => { leaving = false })
    }
    window.addEventListener('beforeunload', capture)
    window.addEventListener('pagehide', persist)
    return () => {
      window.cancelAnimationFrame(frame)
      window.removeEventListener('beforeunload', capture)
      window.removeEventListener('scroll', remember)
      window.removeEventListener('pagehide', persist)
      persist()
    }
  }, [feedOwner, scene, itemsScene, loadingFirst])

  const patchItem = useCallback((id, patch) => {
    setItems((prev) => prev.map((item) => (item.clip_id === id ? { ...item, ...patch } : item)))
    setDeepItem((prev) => (prev && prev.clip_id === id ? { ...prev, ...patch } : prev))
  }, [])

  // FeedPage is keyed by account. Do not let an old queue write as the next account.
  const [actions] = useState(() => createActionQueue(
    (kind, id, active) => api[kind](id, active),
    patchItem,
    setActionError,
    (id, patch) => syncClipProgress(feedOwner, id, patch),
  ))
  useEffect(() => () => actions.clear(), [actions])

  // 进度落盘：只写当前场景自己的列表，空列表不写（首屏已单独清理）。
  useEffect(() => {
    if (library) {
      if (!actions.busy() && items.length) library.page = { items, next_cursor: cursor, has_more: hasMore }
      return
    }
    if (itemsScene !== scene || items.length === 0) return
    if (actions.busy()) {
      // Do not restore an optimistic count after a reload.
      clearFeedProgress(feedOwner, scene)
      return
    }
    saveFeedProgress(feedOwner, scene, { items, cursor, hasMore })
  }, [actions, feedOwner, scene, itemsScene, items, cursor, hasMore])

  // 首屏（含恢复出来的列表）就绪后再预热预加载队列；失败静默，场景切换或离开页面时自动取消。
  const firstPageReady = !library && items.length > 0 && !loadingFirst && !firstError
  useMediaPrefetch(firstPageReady, [scene, firstPageReady])

  // 列表变化但仍缺同一个作品时，保留在途请求；只在目标变化时丢弃响应。
  const activeIndex = clipId ? items.findIndex(item => String(item.clip_id) === clipId) : -1
  // Profile rows need the full detail DTO for counts and viewer state.
  const profileRow = library?.source.kind === 'posts'
  const missingId = profileRow || activeIndex < 0 ? clipId : null
  useEffect(() => {
    setDeepItem(null)
    setDeepError('')
    if (!missingId) return
    let alive = true
    if (library && loadingFirst) return
    api.getClip(missingId)
      .then(data => {
        if (alive) setDeepItem({ ...data, request_id: newClientId('detail') })
      })
      .catch(err => {
        if (alive) setDeepError(err.message)
      })
    return () => { alive = false }
  }, [missingId, library, library && loadingFirst])

  // patchCreator 同步更新同一作者的所有卡片与详情，关注态在当前列表内立即一致。
  const patchCreator = useCallback((creatorId, following) => {
    const apply = (item) =>
      item && item.creator && item.creator.user_id === creatorId
        ? { ...item, creator: { ...item.creator, following } }
        : item
    setItems((prev) => prev.map(apply))
    setDeepItem((prev) => apply(prev))
  }, [])

  useEffect(() => subscribeFollow((owner, creatorId, following) => {
    if (owner !== feedOwner) return
    patchCreator(creatorId, following)
    if (sceneRef.current === 'following') loadFirstPage('following')
  }), [feedOwner, patchCreator, loadFirstPage])

  const followingPending = useRef(new Set())
  async function toggleFollow(item) {
    const creator = item.creator
    if (!creator || !creator.user_id) return
    if (creator.user_id === Number(me && me.user_id)) return
    const next = !creator.following
    if (followingPending.current.has(creator.user_id)) return
    followingPending.current.add(creator.user_id)
    setActionError('')
    try {
      await updateFollow(feedOwner, creator.user_id, next)
    } catch (err) {
      setActionError(err.message)
    } finally {
      followingPending.current.delete(creator.user_id)
    }
  }

  const openUser = useCallback(
    (userId) => {
      if (onOpenUser) onOpenUser(userId)
    },
    [onOpenUser],
  )

  function toggleLike(item) {
    setActionError('')
    return actions.toggle(item, 'like')
  }

  function toggleSave(item) {
    setActionError('')
    return actions.toggle(item, 'save')
  }

  async function loadMore() {
    if (!hasMore || loadingMore || loadingFirst) return
    const seq = firstSeqRef.current
    if (pendingPage.current === seq) return
    pendingPage.current = seq
    prefetchedLength.current = items.length
    setPageFailed(false)
    setLoadingMore(true)
    setActionError('')
    const requestId = newClientId('feed')
    try {
      const current = () => sceneRef.current === scene && firstSeqRef.current === seq
      const next = await nextFeedPage({ scene, cursor, items, limit: PAGE_SIZE, fetchPage: library ? ({ cursor }) => readLibrary(library.source, cursor) : api.feed, current })
      if (!next || !current()) return
      setItems(prev => prev.concat(next.items.map(item => ({ ...item, request_id: requestId }))))
      setCursor(next.next_cursor || '')
      setHasMore(Boolean(next.has_more))
    } catch (err) {
      if (sceneRef.current !== scene || firstSeqRef.current !== seq) return
      // 服务端判定游标无效（400）说明持久化的进度已不可用：清掉坏数据回第一页，不把用户卡在错误态。
      if (!library && err instanceof ApiError && err.code === 400) {
        clearFeedProgress(feedOwner, scene)
        setItems([])
        setCursor('')
        setHasMore(false)
        loadFirstPage(scene)
        return
      }
      setPageFailed(true)
      setActionError(err.message)
    } finally {
      if (pendingPage.current === seq) pendingPage.current = null
      if (sceneRef.current === scene && firstSeqRef.current === seq) setLoadingMore(false)
    }
  }

  // 切换场景写回 URL，前进后退与刷新都能回到同一场景。
  const handleScene = useCallback(
    (next) => {
      navigate(`/feed?scene=${next}`)
    },
    [navigate],
  )

  // 打开详情时暂停所有卡片播放器，并把详情地址写入 URL；from 记录来源列表。
  const openDetail = useCallback(
    (clip) => {
      setPlayingId(null)
      navigate(`/clip/${clip.clip_id}?from=${encodeURIComponent(`/feed?scene=${scene}`)}`)
    },
    [navigate, scene],
  )

  // 关闭弹层回到来源列表；直接粘贴链接进来的默认回最新场景。
  const closeDetail = useCallback(() => {
    setContinuous(false)
    setCinema(false)
    if (library) navigate(-1)
    else navigate(backPath, { replace: true })
  }, [navigate, backPath, library])

  const handleCommentAdded = useCallback(
    (id, count) => {
      syncClipProgress(feedOwner, id, { comment_count: count })
      patchItem(id, { comment_count: count })
    },
    [feedOwner, patchItem],
  )

  const activeItem = (!profileRow && items[activeIndex]) || (deepItem && String(deepItem.clip_id) === clipId ? deepItem : null)

  // 距末尾两条时提前拉一页。整页重复或请求失败时，等用户主动重试。
  useEffect(() => {
    if (library || itemsScene !== scene || activeIndex < 0 || items.length - activeIndex > 3 ||
        prefetchedLength.current === items.length || !hasMore || loadingFirst || loadingMore) return
    void loadMore()
  }, [library, activeIndex, items.length, itemsScene, scene, hasMore, loadingFirst, loadingMore])

  function stepDetail(direction) {
    const nextId = items[activeIndex + direction]?.clip_id
    if (activeIndex < 0 || !nextId) return
    navigate(`/clip/${nextId}?from=${encodeURIComponent(backPath)}`, { replace: true, state: location.state })
  }
  const showSkeleton = loadingFirst && items.length === 0
  const [emptyTitle, emptyHint, emptyAction, emptyIcon] = EMPTY_SCENES[scene]
  const showEmpty = !loadingFirst && !firstError && items.length === 0

  return (
    <div className="pf-feed-page">
      {!library && <header className="pf-feed-heading">
        <h1>发现</h1>
        <SceneTabs scenes={SCENES} scene={scene} onChange={handleScene} hint={SCENE_HINTS[scene]} />
        <button type="button" className="pf-layout-switch" aria-label="首条大图" aria-pressed={wide}
          title={wide ? '切换到网格' : '切换到首条大图'} onClick={switchLayout}>
          <Icon name={wide ? 'grid' : 'wide'} size={20} />
        </button>
        <button type="button" className="pf-feed-refresh" disabled={loadingFirst || loadingMore || Boolean(clipId)}
          onClick={() => { clearFeedProgress(feedOwner, scene); loadFirstPage(scene) }}>
          <Icon name="refresh" size={18} /><span>{loadingFirst ? '刷新中…' : '刷新'}</span>
        </button>
      </header>}

      <ErrorBanner message={firstError} onRetry={() => loadFirstPage(scene)} />

      {actionError ? <Toast message={actionError} tone="error" onDismiss={() => setActionError('')} /> : null}

      {clipId && deepError && !activeItem ? (
        <Toast
          message={deepError}
          tone="error"
          action={{ label: '回到内容流', onClick: closeDetail }}
          onDismiss={closeDetail}
        />
      ) : null}

      {!library && showSkeleton ? (
        <section className="pf-grid" aria-busy="true" aria-label="内容加载中">
          {[0, 1, 2, 3, 4, 5].map((key) => (
            <SkeletonCard key={key} />
          ))}
          <span className="pf-sr-only" role="status">
            正在加载内容
          </span>
        </section>
      ) : null}

      {!library && showEmpty ? (
        <EmptyState
          title={emptyTitle}
          description={emptyHint}
          icon={emptyIcon}
          actionLabel={emptyAction}
          onAction={scene === 'latest' ? onGoPublish : () => handleScene('latest')}
        />
      ) : null}

      {!library && items.length > 0 ? (
        <section className="pf-grid" aria-label="内容列表">
          {items.map((item, index) => (
            <ClipCard
              key={item.request_id + ':' + item.clip_id}
              rank={scene === 'hot' ? index + 1 : undefined}
              feedOwner={feedOwner}
              priority={index === 0}
              featured={wide && index === 0 && Boolean(item.cover_url || item.video_url)}
              item={item}
              scene={scene}
              busy={false}
              onLike={toggleLike}
              onSave={toggleSave}
              onOpen={openDetail}
              suspended={clipId !== null || (playingId !== null && playingId !== item.clip_id)}
              onPlay={setPlayingId}
              viewerId={Number(me && me.user_id) || 0}
              onCreator={openUser}
              onFollow={toggleFollow}
            />
          ))}
        </section>
      ) : null}

      {!library && items.length > 0 ? (
        <footer>
          {hasMore ? (
            <div className="pf-load-more">
              <button type="button" className="pf-primary-btn" onClick={loadMore} disabled={loadingMore || loadingFirst}>
                {loadingMore ? <Spinner label="正在加载更多内容" /> : null}
                {loadingMore ? '加载中…' : '加载更多'}
              </button>
            </div>
          ) : (
            <p className="pf-end">已经到底了</p>
          )}
        </footer>
      ) : null}

      {activeItem ? (
        <DetailSheet
          key={activeItem.clip_id}
          item={activeItem}
          continuous={continuous}
          setContinuous={setContinuous}
          cinema={cinema}
          setCinema={setCinema}
          feedOwner={feedOwner}
          scene={!library && activeIndex >= 0 ? scene : ''}
          index={activeIndex}
          total={items.length}
          onStep={stepDetail}
          onContinue={hasMore ? loadMore : null}
          loadingMore={loadingMore}
          pageFailed={pageFailed}
          onClose={closeDetail}
          onLike={toggleLike}
          onSave={toggleSave}
          onCommentAdded={handleCommentAdded}
          viewerId={Number(me && me.user_id) || 0}
          onCreator={openUser}
          onFollow={toggleFollow}
        />
      ) : null}
    </div>
  )
}
