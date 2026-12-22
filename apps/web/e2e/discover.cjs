// Run from apps/web after npm run build, with playwright-core and Chrome available.
// The only media requests are for repository-owned demo clips. No account or API needed.
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { mkdirSync } = require('node:fs')
const { resolve } = require('node:path')

const films = [
  ['moon', '月光下的星湖', '夜色漫过远山，月亮落进湖心。', '林舟'],
  ['dawn', '晨光穿过山谷', '太阳升起，云层逐渐散开。', '阿禾'],
  ['dusk', '暮色与远山', '日落以前，追着光走。', '小满'],
]
const items = films.map(([key, title, description, nickname], i) => ({
  clip_id: 31 - i, title, description, creator_id: 10 + i,
  creator: { user_id: 10 + i, nickname },
  cover_url: '/demo/' + key + '.jpg', video_url: '/demo/' + key + '.mp4',
  published_at: new Date(Date.now() - (16 + 44 * i) * 60000).toISOString(),
  like_count: 27 + i, save_count: 8 + i, play_count: 501 + i, comment_count: 0,
}))

async function check(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: width > 900 ? 900 : 844 }, hasTouch: width < 600, locale: 'zh-CN' })
  page.setDefaultTimeout(6500)
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => localStorage.setItem('pulsefeed.token', 'test.eyJzdWIiOiI5MDAifQ.test'))
  await page.route('**/demo/*', route => {
    const name = new URL(route.request().url()).pathname.split('/').pop()
    assert.match(name, /^(dawn|moon|dusk)\.(mp4|jpg)$/)
    return route.fulfill({ path: resolve('../../scripts/demo', name) })
  })
  const writes = []
  let retries = 0
  const longFeed = Array.from({ length: 100 }, (_, i) => ({ ...items[i % 3], clip_id: 100 + i }))
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data = { items: [] }
    if (path.endsWith('/users/me')) data = { user_id: 900, nickname: '小林' }
    if (path.endsWith('/unread')) data = { unread: 3 }
    if (path.endsWith('/feed')) data = { items, has_more: false }
    const params = new URL(route.request().url()).searchParams
    if (path.endsWith('/feed') && params.get('scene') === 'hot') {
      if (params.get('cursor') === 'next') {
        retries++
        if (retries === 1) return route.fulfill({ status: 503, json: { code: 503, message: '稍后再试' } })
        await new Promise(resolve => setTimeout(resolve, 250))
        data = { items: [longFeed.at(-1), ...items], has_more: false }
      } else data = { items: longFeed, has_more: true, next_cursor: 'next' }
    }
    if (path.endsWith('/feed') && params.get('scene') === 'following') {
      if (params.get('cursor')) {
        await new Promise(resolve => setTimeout(resolve, 350))
        data = { items: items.slice(1), has_more: false }
      } else data = { items: [items[0]], has_more: true, next_cursor: 'late' }
    }
    if (/\/(like|save)$/.test(path)) {
      const kind = path.split('/').pop()
      const active = route.request().method() === 'PUT'
      writes.push([kind, active])
      if (active) await new Promise(resolve => setTimeout(resolve, 400))
      data = { active, [kind + '_count']: (kind === 'like' ? 27 : 8) + Number(active) }
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.goto('http://127.0.0.1:15173/feed')
  const lead = page.locator('[data-spotlight]').first()
  await lead.waitFor()
  await page.waitForFunction(() => [...document.querySelectorAll('.pf-card img')].every(i => i.complete && i.naturalWidth))
  await page.evaluate(() => document.fonts.ready)
  assert.equal(await page.locator('.pf-card').count(), items.length)
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
  assert.equal(await lead.locator('.pf-cover > img').getAttribute('fetchpriority'), 'high')
  const play = lead.locator('.pf-player-center')
  await play.click({ trial: true })
  const like = lead.locator('[data-kind=like]')
  await like.click({ trial: true })
  await page.mouse.move(0, 0)
  await page.waitForTimeout(250) // Let hover overlays fade before taking the preview.
  await page.screenshot({ path: 'previews/feed-' + width + '.jpg', type: 'jpeg', quality: 89 })
  const layout = page.getByRole('button', { name: '首条大图' })
  await layout.click()
  await lead.waitFor({ state: 'hidden' })
  await page.reload()
  await page.waitForSelector('.pf-card')
  assert.equal(await layout.getAttribute('aria-pressed'), 'false')
  await layout.click()
  await like.click()
  const settled = page.waitForResponse(r => r.url().endsWith('/like') && r.request().method() === 'DELETE')
  await like.click()
  await settled
  await page.waitForFunction(() => sessionStorage.getItem('pulsefeed.feed.v2.900.latest') !== null)
  assert.equal(await like.getAttribute('aria-pressed'), 'false')
  assert.deepEqual(writes, [['like', true], ['like', false]])
  await play.click()
  await page.waitForFunction(() => document.querySelector('.pf-card video').currentTime > 0)
  await page.locator('.pf-card-title-btn').first().click()
  await page.locator('.pf-sheet video').waitFor()
  if (width <= 600) {
    const bar = page.locator('.pf-player-sheet .pf-player-bar')
    assert.ok(await bar.evaluate(el => el.scrollWidth <= el.clientWidth))
    assert.ok(await bar.locator('button').evaluateAll(buttons => buttons.length > 0 && buttons.every(b => b.offsetWidth >= 36 && b.offsetHeight >= 44)))
  }
  await page.getByRole('button', { name: '下一条', exact: true }).first().click()
  await page.waitForURL('**/clip/30?**')
  await page.keyboard.press('Escape')
  await page.locator('.pf-sheet').waitFor({ state: 'hidden' })
  const scenes = page.getByRole('tablist', { name: '内容场景' })
  assert.equal(await scenes.locator('[tabindex="0"]').count(), 1)
  await scenes.locator('[aria-selected=true]').focus()
  for (const [key, label] of [['ArrowLeft','推荐'], ['Home','最新'], ['End','推荐'], ['ArrowRight','最新'], ['ArrowRight','热门']]) {
    await page.keyboard.press(key)
    assert.equal(await scenes.locator(':focus').textContent(), label)
  }
  assert.equal(await scenes.locator('[aria-selected=true]').textContent(), '最新')
  await page.keyboard.press('Enter')
  await page.locator('.pf-card').nth(99).waitFor({ state: 'attached' })
  await page.waitForFunction(() => document.querySelector('.pf-card video'))
  assert.ok(await page.locator('.pf-card video').count() < 30)
  const last = page.locator('.pf-card-title-btn').last()
  await last.scrollIntoViewIfNeeded()
  await page.waitForFunction(() => !document.querySelector('.pf-card video') ||
    !document.querySelector('.pf-card').querySelector('video'))
  await last.click()
  await page.getByText('点击 ↓ 重试').waitFor()
  assert.equal(retries, 1)
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('ArrowDown')
  await page.waitForURL('**/clip/31?**')
  assert.equal(retries, 2)
  assert.equal(await page.locator('.pf-card').count(), 103)
  await page.keyboard.press('Escape')
  await page.locator('.pf-sheet').waitFor({ state: 'hidden' })
  // 弹层解锁滚动后等待浏览器完成布局与滚动锚点调整，再记录用户看到的位置。
  const y = await page.evaluate(() => new Promise(resolve => {
    requestAnimationFrame(() => requestAnimationFrame(() => resolve(scrollY)))
  }))
  assert.ok(y > 1000)
  await page.reload()
  await page.waitForFunction(y => Math.abs(window.scrollY - y) < 3, y)
  console.log('PASS tail retry, dedup, restored offset, mounted players / 103 at', width, await page.locator('.pf-card video').count())
  // A queued step belongs to this sheet, not to a future page.
  await page.getByRole('tab', { name: '关注', exact: true }).click()
  await page.waitForFunction(() => document.querySelectorAll('.pf-card').length === 1)
  await page.locator('.pf-card-title-btn').click()
  await page.locator('.pf-step [role=status]').filter({ hasText: '加载中…' }).waitFor()
  await page.keyboard.press('ArrowDown')
  await page.keyboard.press('Escape')
  await page.waitForFunction(() => document.querySelectorAll('.pf-card').length === 3)
  await page.waitForURL('**/feed?scene=following')
  assert.equal(await page.locator('.pf-sheet').count(), 0)
  if (width === 390 || width === 1440) {
    let releaseCreate
    const heldCreate = new Promise(resolve => { releaseCreate = resolve })
    const submissions = []
    let uploads = 0
    await page.route('**/api/uploads', async route => {
      uploads++
      if (uploads === 1) {
        await new Promise(resolve => setTimeout(resolve, 400))
        return route.fulfill({ json: { code: 0, data: { url: '/aborted.mp4' } } })
      }
      if (uploads === 3) return route.fulfill({ status: 503, json: { code: 503, message: '封面失败' } })
      const url = uploads === 2 ? '/clip.mp4' : '/cover.jpg'
      return route.fulfill({ json: { code: 0, data: { url } } })
    })
    await page.route('**/api/clips', async route => {
      const req = route.request()
      submissions.push([req.headers()['idempotency-key'], req.postDataJSON()])
      if (submissions.length === 1) return route.fulfill({ status: 503, json: { code: 503, message: '创建失败' } })
      if (submissions.length === 2) await heldCreate
      return route.fulfill({ json: { code: 0, data: { clip_id: 95 } } })
    })
    await page.goto('http://127.0.0.1:15173/publish')
    await page.locator('#pf-publish-file').setInputFiles(resolve('../../scripts/demo/dawn.mp4'))
    await page.click('.pf-capture')
    await page.getByText('视频截帧.jpg').waitFor()
    if (width === 1440) {
      await page.fill('#pf-publish-title-input', '晨光穿过山谷')
      await page.mouse.move(0, 0)
      await page.screenshot({ path: 'previews/publish-frame.jpg', quality: 90 })
    }
    await page.locator('#pf-publish-cover').setInputFiles(resolve('../../scripts/demo/dusk.jpg'))
    await page.getByRole('button', { name: '移除封面' }).press('Enter')
    assert.equal(await page.evaluate(() => document.activeElement.id), 'pf-publish-cover')
    await page.locator('#pf-publish-cover').setInputFiles(resolve('../../scripts/demo/dusk.jpg'))
    await page.locator('#pf-publish-title-input').fill('山谷日出')
    const submit = page.locator('.pf-form-actions button[type=submit]')
    const started = page.waitForRequest('**/api/uploads')
    await submit.click()
    await started
    await page.getByText('取消上传', { exact: true }).click()
    await page.getByText(/上传已取消/).waitFor()
    await submit.click()
    await page.getByText('封面失败').waitFor()
    await page.getByText(/视频已上传/).waitFor()
    await submit.click()
    await page.getByText('创建失败').waitFor()
    await page.click('[data-tab=feed]')
    await page.click('[data-tab=publish]')
    assert.equal(await page.inputValue('#pf-publish-title-input'), '山谷日出')
    await page.locator('#pf-publish-file').setInputFiles(resolve('../../scripts/demo/dawn.mp4'))
    try {
      await Promise.all([page.waitForRequest('**/api/clips'), submit.click()])
      await page.click('[data-tab=feed]')
      await page.click('[data-tab=publish]')
      // Bound both response headers and body by the page timeout.
      const lateResponse = page.waitForResponse(async response =>
        response.url().endsWith('/api/clips') && (await response.json()).data.clip_id === 95)
      releaseCreate()
      await lateResponse
    } finally {
      releaseCreate()
    }
    await submit.click()
    await page.getByText('作品发布成功').waitFor()
    assert.equal(uploads, 4)
    assert.equal(submissions.length, 3)
    assert.deepEqual(submissions[1], submissions[2])
    assert.ok(submissions[0][0])
    assert.equal(submissions[0][1].video_url, '/clip.mp4')
    assert.equal(submissions[0][1].cover_url, '/cover.jpg')
    assert.deepEqual(submissions[0], submissions[1])
    console.log('PASS cancel, cover retry, create retry with stable body and key at', width)
  }
  // A slow deep link may outlive a successful first-page request that omits it.
  await page.evaluate(() => sessionStorage.clear())
  await page.route('**/api/clips/888', async route => {
    await new Promise(resolve => setTimeout(resolve, 350))
    await route.fulfill({ json: { code: 0, data: { ...items[0], title: '列表之外', clip_id: 888 } } })
  })
  await page.goto('http://127.0.0.1:15173/clip/888')
  await page.locator('.pf-sheet').getByText('列表之外', { exact: true }).first().waitFor()
  assert.deepEqual(errors, [])
  await page.close()
  console.log('PASS discovery, layout persistence, like, play, next and close at', width)
}

async function checkSessionAndComments(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 844 } })
  page.setDefaultTimeout(6000)
  const commentKeys = []
  let registrations = 0
  let logins = 0
  let attempts = 0
  let following = true
  const comments = Array.from({ length: 24 }, (_, i) => ({ id: i + 1, user_id: 20, content: '留言 ' + (i + 1) }))
  await page.route('**/api/**', async route => {
    const { pathname, searchParams } = new URL(route.request().url())
    let data = {}
    if (pathname === '/api/users') registrations++
    if (pathname === '/api/sessions' && ++logins === 1) {
      return route.fulfill({ status: 503, json: { code: 503, message: '稍后再试' } })
    }
    if (pathname === '/api/sessions') data = { access_token: 'test.eyJzdWIiOiI5MDAifQ.test' }
    if (pathname.endsWith('/users/me')) data = { user_id: 900 }
    if (pathname.endsWith('/following/10')) {
      following = false
      data = { following }
    }
    if (pathname.endsWith('/feed')) {
      const clip = { ...items[0], creator: { ...items[0].creator, following }, video_url: '', cover_url: '', comment_count: 24 }
      data = { items: searchParams.get('scene') === 'following' && !following ? [] : [clip] }
    }
    if (pathname.endsWith('/comments') && route.request().method() === 'POST') {
      commentKeys.push(route.request().headers()['idempotency-key'])
      if (commentKeys.length === 1) return route.abort('connectionreset')
      data = { id: 25, user_id: 900, content: route.request().postDataJSON().content, comment_count: 25 }
    } else if (pathname.endsWith('/comments')) {
      if (searchParams.get('cursor') === 'more') {
        if (++attempts === 1) return route.fulfill({ status: 503, json: { code: 503, message: '稍后重试' } })
        data = { items: comments.slice(19), has_more: false }
      } else data = { items: comments.slice(0, 20), has_more: true, next_cursor: 'more' }
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.goto('http://127.0.0.1:15173/login')
  await page.getByRole('tab', { name: '注册', exact: true }).click()
  await page.fill('#pf-account', 'viewer')
  await page.fill('#pf-password', 'test-only')
  await page.click('.pf-login-submit')
  await page.getByText('注册成功，请重新输入密码登录。').waitFor()
  assert.equal(await page.inputValue('#pf-account'), 'viewer')
  assert.equal(await page.inputValue('#pf-password'), '')
  await page.fill('#pf-password', 'test-only')
  await page.click('.pf-login-submit')
  await page.getByRole('tab', { name: '关注' }).click()
  await page.waitForFunction(() => sessionStorage.getItem('pulsefeed.feed.v2.900.following'))
  await page.getByRole('tab', { name: '最新' }).click()
  await page.click('.pf-card .pf-follow-btn')
  await page.waitForSelector('.pf-card .pf-follow-btn[aria-pressed=false]')
  await page.getByRole('tab', { name: '关注' }).click()
  await page.waitForSelector('.pf-empty')
  await page.waitForFunction(() => document.querySelector('.pf-empty')?.getAnimations().length === 0)
  await page.screenshot({ path: 'previews/empty-' + width + '.jpg', type: 'jpeg', quality: 89 })
  await page.getByRole('tab', { name: '最新' }).click()
  await page.click('.pf-card-title-btn')
  await page.fill('#pf-comment-input', '未发草稿')
  page.once('dialog', dialog => dialog.dismiss())
  await page.keyboard.press('Escape')
  await page.getByText('更多评论', { exact: true }).click()
  await page.locator('.pf-more-comments button').filter({ hasText: '重试' }).click()
  await page.locator('.pf-comment-item').nth(23).waitFor({ state: 'attached' })
  assert.equal(await page.locator('.pf-comment-item').count(), 24)
  assert.equal(await page.inputValue('#pf-comment-input'), '未发草稿')
  await page.click('.pf-comment-form button')
  await page.waitForSelector('.pf-comment-form button:enabled')
  await page.goBack()
  await page.click('.pf-card-title-btn')
  assert.equal(await page.inputValue('#pf-comment-input'), '未发草稿')
  await page.click('.pf-comment-form button')
  await page.locator('.pf-comment-text').filter({ hasText: '未发草稿' }).waitFor({ state: 'attached' })
  assert.equal(await page.inputValue('#pf-comment-input'), '')
  assert.ok(commentKeys[0])
  assert.deepEqual(commentKeys, [commentKeys[0], commentKeys[0]])
  assert.equal(await page.locator('.pf-comment-item').count(), 21)
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: '退出登录' }).click()
  assert.equal(await page.inputValue('#pf-password'), '')
  assert.equal(registrations, 1)
  assert.equal(await page.inputValue('#pf-account'), '')
  await page.close()
  console.log('PASS logout, following, draft, comment pagination and retry at', width)
}

async function checkLibrary(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: 844 }, locale: 'zh-CN' })
  page.setDefaultTimeout(8000)
  const events = []
  const errors = []
  let failSearch = false
  page.on('pageerror', e => errors.push(e.message))
  await page.addInitScript(() => localStorage.setItem('pulsefeed.token', 'test.eyJzdWIiOiI5MDAifQ.test'))
  // Chrome needs a seekable media response to restore the saved position.
  await page.route('**/demo/*', route => {
    const name = new URL(route.request().url()).pathname.split('/').pop()
    assert.match(name, /^(dawn|moon|dusk)\.(mp4|jpg)$/)
    const path = resolve('../../scripts/demo', name)
    const range = /^bytes=(\d+)-$/.exec(route.request().headers().range || '')
    if (!range) return route.fulfill({ path })
    const body = require('node:fs').readFileSync(path)
    const start = Number(range[1])
    return route.fulfill({
      status: 206, contentType: 'video/mp4', body: body.subarray(start),
      headers: { 'Accept-Ranges': 'bytes', 'Content-Range': 'bytes ' + start + '-' + (body.length - 1) + '/' + body.length },
    })
  })
  await page.route('**/api/**', route => {
    const { pathname, searchParams } = new URL(route.request().url())
    let data = { items: [] }
    if (pathname.endsWith('/users/me')) data = { user_id: 900, nickname: '小林', bio: '走过山川，记录光影。' }
    if (pathname.endsWith('/relation')) data = { following_count: 12, follower_count: 36 }
    if (pathname.endsWith('/users/me/clips')) data = {
      items: Array.from({ length: 24 }, (_, i) => ({ ...items[i % 3], clip_id: 200 + i })),
    }
    if (pathname.endsWith('/clips/220')) data = { ...items[2], clip_id: 220 }
    if (pathname.endsWith('/feed')) data = { items }
    if (pathname.endsWith('/clip-play-events')) events.push(route.request().postDataJSON())
    if (pathname.endsWith('/collection')) {
      data = { items: items.filter(clip => clip.title.includes(searchParams.get('q') || '')) }
      if (failSearch && searchParams.has('q')) return route.fulfill({ status: 503, json: { code: 503, message: '暂时不可用' } })
      if (searchParams.get('days') === '7' && searchParams.get('q') === '晨光') data = { items: [] }
      if (searchParams.get('kind') === 'likes') {
        data = searchParams.get('cursor') === 'next'
          ? { items: [items[0], items[2]] }
          : { items: [items[0]], has_more: true, next_cursor: 'next' }
      }
    }
    if (pathname.endsWith('/messages')) data = { items: [{ id: 1, actor_id: 19, kind: 'LIKE', target_id: 31, title: '新的点赞', read: true }] }
    return route.fulfill({ json: { code: 0, data } })
  })
  const capture = async name => {
    await page.waitForFunction(() => [...document.images].every(i => i.complete))
    await page.mouse.move(0, 0)
    await page.waitForTimeout(240)
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
    await page.screenshot({ path: 'previews/' + name + '-' + width + '.jpg', quality: 90, type: 'jpeg' })
  }
  await page.goto('http://127.0.0.1:15173/me')
  await page.locator('.pf-profile-clip').nth(20).press('Enter')
  await page.waitForSelector('.pf-sheet')
  await page.goBack()
  await page.locator('.pf-profile-clip').nth(20).waitFor()
  await page.waitForFunction(() => window.scrollY > 0)
  assert.ok(await page.locator('.pf-profile-clip').nth(20).evaluate(el => document.activeElement === el))
  await page.locator('.pf-library').getByText('收藏').click()
  await page.locator('.pf-profile-clip').nth(2).waitFor()
  await capture('library')
  await page.locator('.pf-library').getByText('点赞').click()
  await page.locator('.pf-collection-more').waitFor()
  await page.locator('.pf-profile-clip').first().click()
  await page.click('button[aria-label="下一条"]')
  await page.waitForURL('**/clip/29?**')
  await page.keyboard.press('Escape')
  await page.locator('.pf-profile-clip').nth(1).waitFor()
  assert.ok(await page.locator('.pf-profile-clip').first().evaluate(el => document.activeElement === el))
  await page.click('.pf-results-head button')
  await page.locator('.pf-collection-more').press('Enter')
  await page.locator('.pf-profile-clip').nth(1).waitFor()
  assert.equal(await page.locator('.pf-profile-clip').count(), 2)
  assert.equal(await page.locator('.pf-profile-clip:focus').getAttribute('aria-label'), '查看作品：暮色与远山')
  await page.locator('.pf-profile-clip').first().click()
  await page.click('button[aria-label="下一条"]')
  await page.waitForURL('**/clip/29?**')
  await page.keyboard.press('Escape')
  await page.waitForSelector('.pf-library')
  await page.locator('.pf-profile-clip').nth(1).waitFor()
  await page.getByRole('button', { name: '搜索作品', exact: true }).click()
  await page.fill('.pf-find input', '晨光')
  await page.click('.pf-find button')
  await page.getByRole('button', { name: '近 7 天' }).click()
  await page.getByRole('button', { name: '查看全部时间' }).click()
  await page.getByRole('button', { name: '查看作品：晨光穿过山谷' }).waitFor()
  assert.equal(new URL(page.url()).searchParams.has('days'), false)
  assert.equal(await page.inputValue('.pf-find input'), '晨光')
  await page.fill('.pf-find input', '无匹配')
  await page.locator('.pf-find input').press('Enter')
  await page.getByRole('button', { name: '修改关键词' }).click()
  assert.equal(await page.locator('.pf-find input:focus').evaluate(i => i.selectionEnd - i.selectionStart), 3)
  await page.fill('.pf-find input', '星湖')
  await page.click('.pf-find button')
  await page.locator('.pf-profile-clip-title mark').waitFor()
  const week = page.waitForRequest(r => r.url().includes('/collection?') && new URL(r.url()).searchParams.get('days') === '7')
  await page.getByRole('button', { name: '近 7 天' }).click()
  await week
  await page.locator('.pf-profile-clip-title mark').waitFor()
  await capture('search')
  failSearch = true
  await page.click('.pf-results-head button')
  await page.waitForSelector('.pf-error-retry')
  assert.equal(await page.locator('.pf-profile-clip-title mark').innerText(), '星湖')
  failSearch = false
  await page.click('.pf-error-retry')
  await page.waitForSelector('.pf-results-head button:enabled')
  assert.equal(await page.locator('.pf-error').count(), 0)
  await page.click('.pf-profile-clip')
  await page.fill('#pf-comment-input', '晚风')
  await page.goBack()
  await page.click('.pf-profile-clip')
  assert.equal(await page.inputValue('#pf-comment-input'), '晚风')
  await page.fill('#pf-comment-input', '')
  await page.keyboard.press('Escape')
  await page.waitForSelector('.pf-profile-clip:focus')
  await page.fill('.pf-find input', '')
  await page.locator('.pf-search-options').getByText('星湖').waitFor()
  await page.getByText('清空记录').click()
  assert.equal(await page.locator('.pf-search-options button').count(), 0)
  await page.click('[data-tab="messages"]')
  await page.click('.pf-message:not(.pf-message-skeleton)')
  await page.waitForSelector('.pf-sheet video')
  await page.selectOption('.pf-speed', '2')
  await page.getByText('沉浸', { exact: true }).click()
  assert.equal(await page.locator('.pf-sheet-info').isVisible(), false)
  await page.getByText('显示详情', { exact: true }).click()
  if (width === 1440) {
    await page.hover('.pf-sheet .pf-player-seek')
    await page.waitForFunction(() => document.querySelector('.pf-seek-preview video')?.readyState >= 2)
    await page.mouse.move(0, 0)
    await page.waitForSelector('.pf-seek-preview', { state: 'hidden' })
  }
  await capture('watch')
  await page.getByText('连播', { exact: true }).click()
  await page.waitForURL('**/clip/30?**')
  await page.waitForFunction(() => document.querySelector('.pf-sheet video')?.currentTime > 0)
  await page.keyboard.press('Escape')
  await page.waitForSelector('.pf-inbox')
  const played = events.filter(e => e.clip_id === 31).map(e => e.event_type)
  assert.equal(played.filter(e => e === 'play').length, 1)
  assert.equal(played.filter(e => e === 'complete').length, 1)
  assert.ok(!played.includes('skip'))

  await page.goto('http://127.0.0.1:15173/me')
  await page.locator('.pf-library').getByText('收藏').click()
  const clip = page.locator('.pf-profile-clip').nth(2)
  await clip.click()
  await page.click('.pf-sheet .pf-player-center')
  await page.waitForFunction(() => document.querySelector('.pf-sheet video')?.currentTime > 1.5)
  await page.keyboard.press('Escape')
  await page.waitForSelector('.pf-sheet', { state: 'hidden' })
  await clip.click()
  await page.locator('.pf-sheet video').evaluate(video => {
    video.addEventListener('seeked', () => { window.resumedAt = video.currentTime }, { once: true })
  })
  await page.click('.pf-sheet .pf-player-center')
  await page.waitForFunction(() => window.resumedAt > 0.5)

  assert.deepEqual(errors, [])
  await page.close()
  console.log('PASS library, search, draft, read notification, cinema, speed, resume, continuous playback at', width)
}

async function run() {
  mkdirSync('previews', { recursive: true })
  const { preview } = await import('vite')
  const server = await preview({ preview: { host: '127.0.0.1', port: 15173, strictPort: true } })
  let browser
  try {
    browser = await chromium.launch(process.env.CHROME_BIN ? { executablePath: process.env.CHROME_BIN } : { channel: 'chrome' })
    for (const width of [390, 1440]) await checkLibrary(browser, width)
    for (const width of [390, 1440]) await checkSessionAndComments(browser, width)
    for (const width of [1440, 390, 320, 768]) await check(browser, width)
    const cover = await browser.newPage({ viewport: { width: 1680, height: 658 } })
    await cover.goto(require('node:url').pathToFileURL(resolve('e2e/cover.html')).href)
    assert.ok(await cover.evaluate(() => [...document.images].every(i => i.naturalWidth)))
    await cover.screenshot({ path: 'previews/cover.jpg', type: 'jpeg', quality: 93 })
  } finally {
    await browser?.close()
    server.httpServer.close()
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
