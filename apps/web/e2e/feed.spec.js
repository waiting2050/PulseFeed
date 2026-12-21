import { test, expect } from '@playwright/test'

test('slow deep link opens after feed and reports a single play and completion', async ({ page }) => {
  const events = []
  await page.addInitScript(() => localStorage.setItem('pulsefeed.token', 'test'))
  let release
  const waitForFeed = new Promise(resolve => { release = resolve })
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data = {}
    if (path === '/api/feed') data = { items: [{ clip_id: 1, title: 'first' }] }
    if (path === '/api/clips/42') {
      await waitForFeed
      data = { clip_id: 42, creator_id: 2, title: 'older', video_url: '/fake.mp4' }
    }
    if (path === '/api/clip-play-events') events.push(route.request().postDataJSON())
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.route('**/fake.mp4', route => route.fulfill({ status: 204 }))
  await page.addInitScript(() => {
    // 控制媒体事件顺序，不依赖浏览器解码器。
    document.addEventListener('error', e => {
      if (e.target instanceof HTMLVideoElement) e.stopImmediatePropagation()
    }, true)
  })
  await page.goto('/clip/42', { waitUntil: 'domcontentloaded' })
  await expect(page.locator('.pf-card')).toHaveCount(1)
  release()
  const video = page.locator('.pf-sheet-media video')
  await expect(video).toHaveCount(1)
  for (const event of ['play','playing','pause','play','ended']) await video.dispatchEvent(event)
  await expect.poll(() => events.filter(e => e.clip_id === 42).map(e => e.event_type).sort())
    .toEqual(['complete','play'])
})
