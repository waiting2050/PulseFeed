import { recall, remember } from '../lib/reading.js'
// PublishPage.jsx 提供上传到创建内容的完整表单、素材预览与分阶段状态反馈。
import React, { useEffect, useRef, useState } from 'react'
import Icon from '../components/Icon.jsx'
import Spinner from '../components/Spinner.jsx'
import Toast from '../components/Toast.jsx'
import { api, newClientId } from '../lib/api.js'
import { formatFileSize } from '../lib/format.js'

const STAGE_LABELS = {
  capturing: '正在截取封面…',
  uploading: '正在上传素材…',
  cover: '正在上传封面…',
  creating: '正在创建内容…',
}

// 标题按字符（Unicode 码点）计数，与后端 rune 口径一致；页面沿用既有 120 字上限，
// HTML maxLength 取后端列宽 128 作为兜底，保证不会出现前端放行、后端拒绝。
const TITLE_MAX_CHARS = 120
const TITLE_HTML_MAX = 128
// 简介可选，按字符（Unicode 码点）计数，与后端 rune 上限 1000 一致；
// 不设 HTML maxLength，避免 emoji 被按 UTF-16 单元截断，超限时提交前给出明确错误。
const DESCRIPTION_MAX_CHARS = 1000

// 与后端 upload handler 的硬上限保持一致：视频 512MB、图片 20MB。
// 选中文件即校验，避免等整个请求发出后才由后端拒绝。
const VIDEO_MAX_BYTES = 512 * 1024 * 1024
const IMAGE_MAX_BYTES = 20 * 1024 * 1024

// oversizeMessage 返回超出上限时的提示；未超限或未选文件时返回空串。
function oversizeMessage(picked, maxBytes, label) {
  if (!picked || picked.size <= maxBytes) return ''
  const limitMB = Math.round(maxBytes / (1024 * 1024))
  return `${label}文件超过大小上限（${limitMB}MB），当前 ${formatFileSize(picked.size)}`
}

function usePreview(file) {
  const [src, setSrc] = useState('')
  useEffect(() => {
    if (!file) {
      setSrc('')
      return
    }
    const url = URL.createObjectURL(file)
    setSrc(url)
    return () => URL.revokeObjectURL(url)
  }, [file])
  return src
}

// A reselected file gets a different File object. Compare in bounded blocks
// only when a previous create request still needs confirmation.
async function sameFile(a, b, signal) {
  if (a === b) return true
  if (!a || !b || a.size !== b.size) return false
  const block = 1024 * 1024
  for (let offset = 0; offset < a.size; offset += block) {
    signal.throwIfAborted()
    const [x, y] = await Promise.all([a, b].map(file => file.slice(offset, offset + block).arrayBuffer()))
    const left = new Uint8Array(x), right = new Uint8Array(y)
    for (let i = 0; i < left.length; i++) if (left[i] !== right[i]) return false
  }
  return true
}

export default function PublishPage({ feedOwner, onCreated, onPublished }) {
  const draftKey = 'publish:' + feedOwner
  const [saved] = useState(() => recall(draftKey))
  const [title, setTitle] = useState(saved?.title || '')
  const [description, setDescription] = useState(saved?.description || '')
  const [file, setFile] = useState(saved?.file || null)
  const [cover, setCover] = useState(saved?.cover || null)
  const previewRef = useRef(null)
  const coverPreview = usePreview(cover)
  const videoPreview = usePreview(file)
  const [dragging, setDragging] = useState(false)
  const [previewFailed, setPreviewFailed] = useState(false)
  const [stage, setStage] = useState('')
  const [uploadProgress, setUploadProgress] = useState(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState(saved ? '已恢复本页草稿' : '')
  const [session] = useState(() => saved?.session || { assets: new WeakMap(), pending: null })
  const assets = session.assets
  useEffect(() => {
    remember(draftKey, title || description || file || cover ? { title, description, file, cover, session } : null)
  }, [draftKey, title, description, file, cover, session])
  const coverInput = useRef(null)
  const activeUpload = useRef(null)
  useEffect(() => () => activeUpload.current?.abort(), [])

  // File 对象按身份区分，替换同名文件也不能复用上一次的 URL。
  async function uploadOnce(source, kind, signal) {
    if (assets.has(source)) return assets.get(source)
    setStage(kind === 'cover' ? 'cover' : 'uploading')
    let baseline
    function showProgress(progress) {
      const now = performance.now()
      if (!baseline || progress.loaded < baseline.loaded) baseline = { loaded: progress.loaded, now }
      const elapsed = (now - baseline.now) / 1000
      const rate = elapsed >= 0.25 ? (progress.loaded - baseline.loaded) / elapsed : 0
      setUploadProgress({ ...progress, rate })
    }
    const result = kind === 'cover'
      ? await api.uploadFile(source, kind, signal)
      : await api.uploadVideo(source, { onProgress: showProgress, signal })
    signal.throwIfAborted()
    assets.set(source, result)
    return result
  }

  const submitting = Boolean(stage)
  const titleLength = [...title.trim()].length
  const descriptionLength = [...description.trim()].length

  // 拒绝不合法的替换，保留当前已选素材。
  function pickVideo(picked) {
    if (!picked || submitting) return
    const message = oversizeMessage(picked, VIDEO_MAX_BYTES, '视频')
    if (message || !/\.(mp4|mov|webm)$/i.test(picked.name)) {
      setError(message || '请选择 MP4、MOV 或 WebM 视频')
      return
    }
    setError('')
    setNotice('')
    setFrameReady(false)
    setPreviewFailed(false)
    setFile(picked)
  }

  function handleCoverChange(event) {
    const picked = event.target.files?.[0]
    event.target.value = ''
    if (!picked) return
    const message = oversizeMessage(picked, IMAGE_MAX_BYTES, '封面')
    if (message || !/\.(jpe?g|png|webp)$/i.test(picked.name)) {
      setError(message || '请选择 JPG、PNG 或 WebP 图片')
      return
    }
    setError('')
    setCover(picked)
  }

  const [frameReady, setFrameReady] = useState(false)

  function captureCover() {
    const video = previewRef.current
    if (!video || video.readyState < 2 || !video.videoWidth || submitting) return
    video.pause()
    const canvas = document.createElement('canvas')
    const scale = Math.min(1, 1600 / Math.max(video.videoWidth, video.videoHeight))
    canvas.width = Math.max(1, Math.round(video.videoWidth * scale))
    canvas.height = Math.max(1, Math.round(video.videoHeight * scale))
    const context = canvas.getContext('2d')
    if (!context) return setError('截帧不可用，请选择封面图片')
    context.drawImage(video, 0, 0, canvas.width, canvas.height)
    setStage('capturing')
    canvas.toBlob(blob => {
      setStage('')
      if (!blob) return setError('无法保存截图，请选择其他画面')
      setError('')
      setCover(new File([blob], '视频截帧.jpg', { type: 'image/jpeg' }))
    }, 'image/jpeg', 0.9)
  }

  async function handleSubmit(event) {
    event.preventDefault()
    setError('')
    setNotice('')
    if (!title.trim()) {
      setError('请填写标题')
      return
    }
    if (titleLength > TITLE_MAX_CHARS) {
      setError(`标题最多 ${TITLE_MAX_CHARS} 个字符，当前 ${titleLength} 个字符`)
      return
    }
    if (descriptionLength > DESCRIPTION_MAX_CHARS) {
      setError(`简介最多 ${DESCRIPTION_MAX_CHARS} 个字符，当前 ${descriptionLength} 个字符`)
      return
    }
    if (!file) {
      setError('请选择要上传的素材文件')
      return
    }

    if (submitting || activeUpload.current) return
    const controller = new AbortController()
    const { signal } = controller
    activeUpload.current = controller
    try {
      setUploadProgress(null)
      setStage('uploading')
      const pending = session.pending
      const retry = pending && pending.title === title.trim() && pending.description === description.trim() &&
        await sameFile(pending.file, file, signal) && await sameFile(pending.cover, cover, signal)
      signal.throwIfAborted()
      if (retry) {
        assets.set(file, assets.get(pending.file))
        if (cover) assets.set(cover, assets.get(pending.cover))
      }
      // 短视频仍走单请求；超过 16MiB 时 uploadVideo 内部切到分片通道并回报进度。
      const uploaded = await uploadOnce(file, 'video', signal)

      // 后端抽帧成功时回传 cover_url，未手动选封面则直接沿用首帧；时长同样透传给创建接口。
      let coverUrl = uploaded.cover_url || ''
      const durationMs = uploaded.duration_ms || 0
      if (cover) {
        const uploadedCover = await uploadOnce(cover, 'cover', signal)
        coverUrl = uploadedCover.url
      }

      signal.throwIfAborted()
      setStage('creating')
      const intent = retry ? pending : { file, cover, title: title.trim(), description: description.trim(), key: newClientId('pf') }
      session.pending = intent
      await api.publishClip({
        title: title.trim(),
        description: description.trim(),
        fileUrl: uploaded.url,
        coverUrl,
        durationMs,
        idempotencyKey: intent.key,
      })
      // A replacement page may already be using this draft. A late response
      // from the old page must not erase its retry key or local edits.
      if (signal.aborted) return
      if (session.pending === intent) {
        session.pending = null
        const latest = recall(draftKey)
        if (latest?.file === file && latest.cover === cover && latest.title === title && latest.description === description) remember(draftKey, null)
      }
      setTitle('')
      setDescription('')
      setFile(null)
      setCover(null)
      onCreated?.()
      setNotice('作品发布成功')
    } catch (err) {
      setError(signal.aborted ? '上传已取消，已保留所选素材。' : err.message)
    } finally {
      activeUpload.current = null
      setStage('')
      setUploadProgress(null)
    }
  }

  return (
    <section className="pf-form-page pf-publish" aria-labelledby="pf-publish-title">
      <h1 id="pf-publish-title" className="pf-page-title">发布作品</h1>
      <form className="pf-composer" onSubmit={handleSubmit} noValidate>
        <div className="pf-form-card pf-material">
          <h2>视频素材</h2>
          {videoPreview && !previewFailed && (
            <video aria-label="视频预览" ref={previewRef} className="pf-preview" src={videoPreview} controls playsInline
              preload="auto" onLoadedData={() => setFrameReady(true)} onError={() => setPreviewFailed(true)} />
          )}
          {videoPreview && !previewFailed && (
            <button type="button" className="pf-ghost-btn pf-capture" disabled={!frameReady || submitting}
              onClick={captureCover}>截取当前画面作封面</button>
          )}
          {previewFailed && file && <p role="status">当前浏览器无法预览这个视频，请检查文件格式。</p>}
          <label className="pf-file pf-drop" data-drag={dragging} data-picked={!!file}
            onDragOver={event => { event.preventDefault(); if (!submitting) setDragging(true) }}
            onDragLeave={() => setDragging(false)}
            onDrop={event => {
              event.preventDefault()
              setDragging(false)
              pickVideo(event.dataTransfer.files[0])
            }}>
            <input id="pf-publish-file" type="file" aria-label="选择视频" aria-describedby="pf-video-meta" accept=".mp4,.mov,.webm"
              onChange={event => { pickVideo(event.target.files?.[0]); event.target.value = '' }}
              disabled={submitting} />
            <span className="pf-file-icon"><Icon name="upload" size={24} /></span>
            <span className="pf-file-text">
              <strong>{file ? file.name : '拖入视频或点击选择'}</strong>
              <span className="pf-file-meta" id="pf-video-meta" role="status">{file ? formatFileSize(file.size) + ' · 点击更换' : 'MP4 / MOV / WebM · 最大 512 MB'}</span>
            </span>
          </label>
          {file && <div className="pf-preview-info">
            <span>预览</span>
            <strong>{title.trim() || '未填写标题'}</strong>
            {description.trim() && <p>{description.trim()}</p>}
          </div>}
        </div>
        <div className="pf-form-card pf-copy">
          <h2>作品信息</h2>
          {(file || cover || title || description) && (
            <div className="pf-draft-note">
              <span>本标签页内保留草稿，刷新后清除</span>
              <button type="button" disabled={submitting} onClick={() => {
                if (!window.confirm('清除本页文案和所选素材？已发布的作品不受影响。')) return
                session.pending = null
                setTitle('')
                setDescription('')
                setFile(null)
                setCover(null)
                setNotice('')
                setError('')
              }}>清空草稿</button>
            </div>
          )}
          <div className="pf-field">
            <label htmlFor="pf-publish-title-input">标题</label>
            <input
              id="pf-publish-title-input"
              value={title}
              onChange={(event) => setTitle(event.target.value)}
              placeholder="一句话说清这条内容"
              maxLength={TITLE_HTML_MAX}
              aria-describedby="pf-publish-title-hint"
              disabled={submitting}
              required
            />
            <span
              id="pf-publish-title-hint"
              className="pf-field-hint"
              role="status"
              aria-live="polite"
            >
              {titleLength}/{TITLE_MAX_CHARS} 个字符{titleLength > TITLE_MAX_CHARS ? '，已超出上限' : ''}
            </span>
          </div>

          <div className="pf-field">
            <label htmlFor="pf-publish-description">简介（可选）</label>
            <textarea
              id="pf-publish-description"
              value={description}
              onChange={(event) => setDescription(event.target.value)}
              placeholder="补充内容背景、看点或拍摄信息"
              rows={4}
              aria-describedby="pf-publish-description-hint"
              disabled={submitting}
            />
            <span
              id="pf-publish-description-hint"
              className="pf-field-hint"
              role="status"
              aria-live="polite"
            >
              {descriptionLength}/{DESCRIPTION_MAX_CHARS} 个字符
              {descriptionLength > DESCRIPTION_MAX_CHARS ? '，已超出上限' : ''}
            </span>
          </div>

          <div className="pf-field pf-cover-picker">
            <label htmlFor="pf-publish-cover">作品封面（可选）</label>
            <label className="pf-file" htmlFor="pf-publish-cover">
              <input ref={coverInput} id="pf-publish-cover" type="file" accept=".jpg,.jpeg,.png,.webp"
                onChange={handleCoverChange} disabled={submitting} />
              {coverPreview ? <img src={coverPreview} alt="封面预览" /> : <Icon name="plus" size={20} />}
              <span className="pf-file-text">{cover ? cover.name : '选择封面图片'}
                <span className="pf-file-meta">JPG / PNG / WebP · 最大 20 MB</span>
              </span>
            </label>
            {cover ? <button className="pf-ghost-btn" type="button" disabled={submitting}
              onClick={() => { setCover(null); coverInput.current.focus() }}>移除封面</button> :
              <span className="pf-field-hint">留空时将尝试使用视频首帧。</span>}
          </div>

          {error ? <Toast message={error} tone="error" onDismiss={() => setError('')} /> : null}

          {notice ? (
            <Toast
              message={notice}
              tone="success"
              onDismiss={() => setNotice('')}
              action={notice === '作品发布成功' ? { label: '查看我的作品', onClick: onPublished } : undefined}
            />
          ) : null}

          {stage ? (
            <p className="pf-note" role="status" aria-live="polite">
              {stage === 'uploading' && uploadProgress
                ? <>
                    <progress className="pf-upload-meter" value={uploadProgress.loaded} max={uploadProgress.total} aria-label="视频上传进度" />
                    {uploadProgress.loaded === uploadProgress.total ? '分片已传完，正在合并…' : (
                      <>
                        已上传 {uploadProgress.percent}% · {uploadProgress.partsDone}/{uploadProgress.totalParts} 分片
                        {uploadProgress.rate > 0 && <> · 平均 {formatFileSize(uploadProgress.rate)}/s · 约剩 {Math.ceil((uploadProgress.total - uploadProgress.loaded) / uploadProgress.rate)} 秒</>}
                      </>
                    )}
                  </>
                : STAGE_LABELS[stage]}
            </p>
          ) : null}

          {!stage && file && assets.has(file) && (
            <p className="pf-field-hint" role="status">视频已上传，继续发布时无需重传。</p>
          )}
          <div className="pf-form-actions">
            {(stage === 'uploading' || stage === 'cover') && (
              <button type="button" className="pf-ghost-btn"
                onClick={() => activeUpload.current?.abort()}>取消上传</button>
            )}
            <button type="submit" className="pf-primary-btn" disabled={submitting}>
              {submitting ? <Spinner label={STAGE_LABELS[stage]} /> : null}
              {submitting ? '处理中…' : file && assets.has(file) ? '继续发布' : '上传并发布'}
            </button>
          </div>
        </div>
      </form>
    </section>
  )
}
