// LoginPage.jsx 提供登录/注册视图：左侧品牌舞台 + 右侧表单卡，窄屏收为单列。
import React, { useState } from 'react'
import Icon from '../components/Icon.jsx'
import Spinner from '../components/Spinner.jsx'

import { api } from '../lib/api.js'

export default function LoginPage({ onSuccess }) {
  const [mode, setMode] = useState('login')
  const [account, onAccount] = useState('')
  const [password, onPassword] = useState('')
  const [nickname, onNickname] = useState('')
  const [authError, setAuthError] = useState('')
  const [busy, setBusy] = useState(false)

  function onMode(next) {
    if (busy || mode === next) return
    setMode(next)
    onPassword('')
    setAuthError('')
  }

  async function onSubmit(event) {
    event.preventDefault()
    setAuthError('')
    setBusy(true)
    let registered = false
    try {
      if (mode === 'register') {
        await api.register({ account, password, nickname })
        registered = true
        setMode('login')
      }
      const data = await api.login({ account, password })
      const nextToken = (data && data.access_token) || ''
      if (!nextToken) throw new Error('登录响应缺少 access_token')
      onSuccess()
    } catch (err) {
      if (registered) onPassword('')
      setAuthError(registered ? '注册成功，请重新输入密码登录。' : err.message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <main className="pf-login">
      <div className="pf-login-wrap">
        <section className="pf-stage" aria-hidden="true">
          <div className="pf-brand pf-stage-brand">
            <span className="pf-brand-mark">
              <Icon name="pulse" size={20} />
            </span>
            <span className="pf-brand-name">
              Pulse<em>Feed</em>
            </span>
          </div>
          <h1>每一帧，<br />都有回响。</h1>
          <p className="pf-stage-lead">发现喜欢的作品，分享自己的视角。</p>
          <svg className="pf-signal" aria-hidden="true" viewBox="0 0 600 310" preserveAspectRatio="none">
            {Array.from({ length: 46 }, (_, i) => (
              <path key={i} d={`M-10 ${178 + i * 2} C140 ${290 - i * 4}, 140 ${-100 + i * 8}, 315 ${130 + i * 2} S500 ${240 - i * 5}, 610 ${28 + i * 3}`}
                fill="none" stroke={`hsl(${343 + i * 0.9} 98% 67%)`} strokeWidth="1.6" />
            ))}
          </svg>
        </section>

        <section className="pf-login-card" aria-labelledby="pf-login-title">
          <h2 id="pf-login-title">{mode === 'login' ? '欢迎回来' : '创建账号'}</h2>
          <p className="pf-login-sub">
            {mode === 'login' ? '登录后，继续探索你的短视频。' : '注册完成后会自动登录。'}
          </p>

          <div className="pf-seg" role="tablist" aria-label="登录或注册">
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'login'}
              onClick={() => onMode('login')}
            >
              登录
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={mode === 'register'}
              onClick={() => onMode('register')}
            >
              注册
            </button>
          </div>

          <form onSubmit={onSubmit} noValidate>
            <div className="pf-field">
              <label htmlFor="pf-account">账号</label>
              <input
                id="pf-account"
                value={account}
                onChange={(event) => onAccount(event.target.value)}
                autoComplete="username"
                placeholder="请输入账号"
                required
              />
            </div>
            <div className="pf-field">
              <label htmlFor="pf-password">密码</label>
              <input
                id="pf-password"
                type="password"
                value={password}
                onChange={(event) => onPassword(event.target.value)}
                autoComplete={mode === 'register' ? 'new-password' : 'current-password'}
                placeholder="请输入密码"
                required
              />
            </div>
            {mode === 'register' ? (
              <div className="pf-field">
                <label htmlFor="pf-nickname">昵称（可选）</label>
                <input
                  id="pf-nickname"
                  value={nickname}
                  onChange={(event) => onNickname(event.target.value)}
                  autoComplete="nickname"
                  maxLength={64}
                  placeholder="不填则使用默认昵称"
                />
              </div>
            ) : null}

            {authError ? (
              <p className="pf-form-error" role="alert" aria-live="polite">
                {authError}
              </p>
            ) : null}

            <button type="submit" className="pf-primary-btn pf-login-submit" disabled={busy}>
              {busy ? <Spinner label="正在登录" /> : null}
              {busy ? '处理中…' : mode === 'login' ? '登录' : '注册并登录'}
            </button>
          </form>

          <div className="pf-login-foot">
            <span>{mode === 'login' ? '还没有账号？' : '已有账号？'}</span>
            <button
              type="button"
              className="pf-ghost-btn"
              onClick={() => onMode(mode === 'login' ? 'register' : 'login')}
            >
              {mode === 'login' ? '去注册' : '去登录'}
            </button>
          </div>
        </section>
      </div>
    </main>
  )
}
