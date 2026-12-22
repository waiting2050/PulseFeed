// App.jsx 只保留应用外壳与登录态：顶栏、路由页面、用户资料与未读数；各页自行加载数据。
// 路由把原先的 tab/scene 状态搬进 URL，刷新与前进后退都能还原当前页面。
import React, { useCallback, useEffect, useState } from 'react'
import { Navigate, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import TopBar from './components/TopBar.jsx'
import EmptyState from './components/EmptyState.jsx'
import { SearchPage } from './components/Collection.jsx'
import LoginPage from './pages/LoginPage.jsx'
import FeedPage from './pages/FeedPage.jsx'
import PublishPage from './pages/PublishPage.jsx'
import MessagesPage from './pages/MessagesPage.jsx'
import PlaybackPage from './pages/PlaybackPage.jsx'
import ProfilePage from './pages/ProfilePage.jsx'
import { clearFeedProgress, feedCacheOwner } from './lib/feedProgress.js'
import {
  api,
  clearSession,
  getToken,
  hydrateToken,
  invalidatePlaybackConfig,
  loadPlaybackConfig,
  subscribeSession,
} from './lib/api.js'

// readNext 只接受站内绝对路径，避免登录回跳被外部地址利用。
function readNext(search) {
  const value = new URLSearchParams(search).get('next')
  if (!value || !value.startsWith('/') || value.startsWith('//')) return ''
  return value
}

function tabForPath(pathname) {
  if (pathname === '/me' || pathname.startsWith('/users/')) return 'profile'
  if (pathname === '/search') return 'search'
  if (pathname.startsWith('/publish')) return 'publish'
  if (pathname.startsWith('/messages')) return 'messages'
  if (pathname.startsWith('/playback')) return 'playback'
  return 'feed'
}

// NotFound 兜住未匹配路径，给出返回内容流的入口而不是白屏。
function NotFound({ onBack }) {
  return (
    <div className="pf-feed-page">
      <EmptyState
        title="页面不存在"
        description="这个地址没有对应的页面，返回内容流继续浏览。"
        actionLabel="回到内容流"
        onAction={onBack}
      />
    </div>
  )
}

export default function App() {
  const location = useLocation()
  const navigate = useNavigate()
  const [token, setTokenState] = useState(() => hydrateToken())
  const feedOwner = feedCacheOwner(token)
  const [me, setMe] = useState(null)
  const [unread, setUnread] = useState(0)

  // 登录态唯一的写入方是 api.js：登录、刷新、登出、跨标签页同步都经订阅回传。
  useEffect(
    () =>
      subscribeSession((next) => {
        setTokenState(next)
        if (!next) {
          setMe(null)
          setUnread(0)
        }
      }),
    [],
  )

  useEffect(() => {
    if (!token) {
      setMe(null)
      setUnread(0)
      return undefined
    }
    let alive = true
    api
      .me()
      .then((data) => {
        if (alive) setMe(data)
      })
      .catch(() => {})
    api
      .unread()
      .then((data) => {
        if (alive) setUnread((data && data.unread) || 0)
      })
      .catch(() => {})
    // 登录后读取一次播放配置并缓存，播放结算直接复用，不在每次播放时请求。
    loadPlaybackConfig().catch(() => {})
    return () => {
      alive = false
    }
  }, [token])

  async function handleLogout() {
    try {
      await api.logout()
    } catch {
      // 登出失败不阻塞本地状态清理。
    }
    invalidatePlaybackConfig()
    clearSession()
    setMe(null)
    setUnread(0)
    navigate('/login', { replace: true })
  }

  const handleUnreadChange = useCallback((value) => setUnread(value), [])

  const handleTab = useCallback(
    (key) => {
      navigate(key === 'feed' ? '/feed' : `/${key}`)
    },
    [navigate],
  )

  if (!token || !getToken()) {
    return (
      <Routes>
        <Route
          path="/login"
          element={
            <LoginPage onSuccess={() => {
              setTokenState(getToken())
              navigate(readNext(location.search) || '/feed', { replace: true })
            }} />
          }
        />
        {/* 未登录访问任意深链都先去登录，登录成功后回到原地址。 */}
        <Route
          path="*"
          element={
            <Navigate
              to={`/login?next=${encodeURIComponent(location.pathname + location.search)}`}
              replace
            />
          }
        />
      </Routes>
    )
  }

  return (
    <div className="pf-app">
      <TopBar
        tab={tabForPath(location.pathname)}
        onTab={handleTab}
        unread={unread}
        me={me}
        onLogout={handleLogout}
        onProfile={() => navigate('/me')}
      />

      <main className="pf-main">
        <Routes>
          <Route index element={<Navigate to="/feed" replace />} />
          <Route path="/login" element={<Navigate to="/feed" replace />} />
          <Route
            path="/feed"
            element={
              <FeedPage
                key={feedOwner}
                feedOwner={feedOwner}
                me={me}
                onGoPublish={() => navigate('/publish')}
                onOpenUser={(userId) => navigate(`/users/${userId}`)}
              />
            }
          />
          <Route path="/search" element={<SearchPage feedOwner={feedOwner} key={feedOwner + location.search} />} />
          <Route path="/publish" element={<PublishPage key={feedOwner} feedOwner={feedOwner}
            onCreated={() => clearFeedProgress(feedOwner, 'latest')}
            onPublished={() => navigate('/me')}
          />} />
          <Route path="/messages" element={<MessagesPage key={feedOwner} unread={unread} onUnreadChange={handleUnreadChange} />} />
          <Route path="/playback" element={<PlaybackPage />} />
          <Route path="/me" element={<ProfilePage key={feedOwner + location.pathname} feedOwner={feedOwner} me={me} onMeChange={setMe} />} />
          <Route path="/users/:userId" element={<ProfilePage key={feedOwner + location.pathname} feedOwner={feedOwner} me={me} onMeChange={setMe} />} />
          {/* 单条内容深链：详情弹层由 FeedPage 按 URL 渲染，列表仍留在背后作为关闭后的落点。 */}
          <Route
            path="/clip/:clipId"
            element={
              <FeedPage
                key={feedOwner + (location.state?.key || '')}
                feedOwner={feedOwner}
                me={me}
                onGoPublish={() => navigate('/publish')}
                onOpenUser={(userId) => navigate(`/users/${userId}`)}
              />
            }
          />
          <Route path="*" element={<NotFound onBack={() => navigate('/feed')} />} />
        </Routes>
      </main>
    </div>
  )
}
