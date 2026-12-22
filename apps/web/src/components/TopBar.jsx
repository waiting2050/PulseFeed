// TopBar.jsx 提供全局导航外壳：品牌、页面切换、未读数、用户头像与退出。
import React from 'react'
import Icon from './Icon.jsx'
import Avatar from './Avatar.jsx'

const TABS = [
  { key: 'feed', label: '发现', icon: 'home' },
  { key: 'search', label: '搜索作品', icon: 'search' },
  { key: 'messages', label: '消息', icon: 'bell' },
  { key: 'playback', label: '播放设置', icon: 'sliders' },
  { key: 'publish', label: '发布作品', icon: 'plus' },
]

export default function TopBar({ tab, onTab, unread, me, onLogout, onProfile }) {
  return (
    <header className="pf-topbar">
      <div className="pf-topbar-inner">
        <button type="button" className="pf-brand" onClick={() => onTab('feed')} aria-label="PulseFeed 首页">
          <span className="pf-brand-mark" aria-hidden="true">
            <Icon name="pulse" size={20} />
          </span>
          <span className="pf-brand-name">
            Pulse<em>Feed</em>
          </span>
        </button>

        <nav className="pf-nav" aria-label="主导航">
          {TABS.map((entry) => (
            <button
              key={entry.key}
              type="button"
              className="pf-nav-item" data-tab={entry.key}
              aria-current={tab === entry.key ? 'page' : undefined}
              onClick={() => onTab(entry.key)}
            >
              <Icon name={entry.icon} size={21} />
              {entry.label}
              {entry.key === 'messages' && unread > 0 ? (
                <span className="pf-nav-badge" aria-label={`未读 ${unread} 条`}>
                  {unread}
                </span>
              ) : null}
            </button>
          ))}
        </nav>

        <div className="pf-topbar-right">
          <button type="button" className="pf-icon-btn pf-search-open" aria-label="搜索作品" title="搜索作品"
            aria-current={tab === 'search' ? 'page' : undefined} onClick={() => onTab('search')}>
            <Icon name="search" size={20} />
          </button>
          <button type="button" className="pf-avatar-btn" onClick={onProfile} aria-current={tab === 'profile' ? 'page' : undefined} aria-label="我的主页">
            <Avatar name={(me && me.nickname) || '我'} src={me && me.avatar_url} />
            <span>{me?.nickname || '我的主页'}</span>
          </button>
          <button type="button" className="pf-icon-btn" onClick={onLogout} aria-label="退出登录">
            <Icon name="logout" size={20} />
          </button>
        </div>
      </div>
    </header>
  )
}
