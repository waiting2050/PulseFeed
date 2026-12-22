// SceneTabs.jsx 提供 Feed 四场景切换，使用 tablist 语义与键盘可达的按钮。
import React from 'react'

export default function SceneTabs({ scenes, scene, onChange, hint }) {
  // 方向键只移动焦点，确认后才请求新场景，避免扫过标签时重复加载。
  function moveFocus(event, index) {
    if (event.altKey || event.ctrlKey || event.metaKey) return
    const count = scenes.length
    const target = {
      ArrowLeft: (index + count - 1) % count,
      ArrowRight: (index + 1) % count,
      Home: 0,
      End: count - 1,
    }[event.key]
    if (!Number.isInteger(target)) return
    event.preventDefault()
    event.currentTarget.parentElement.children[target].focus()
  }

  return (
    <div className="pf-scene-row">
      <div className="pf-scene-tabs" role="tablist" aria-label="内容场景">
        {scenes.map((entry, index) => (
          <button
            key={entry.key}
            type="button"
            role="tab"
            className="pf-scene"
            aria-selected={scene === entry.key}
            tabIndex={scene === entry.key ? 0 : -1}
            onKeyDown={event => moveFocus(event, index)}
            onClick={() => onChange(entry.key)}
          >
            {entry.label}
          </button>
        ))}
      </div>
      {hint ? <span className="pf-scene-hint">{hint}</span> : null}
    </div>
  )
}
