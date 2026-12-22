const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { pathToFileURL } = require('node:url')
const { resolve } = require('node:path')
const url = pathToFileURL(resolve(__dirname, '../../../scripts/demo/index.html')).href

async function test(browser, width, height) {
  const page = await browser.newPage({ viewport:{width, height}, hasTouch:width < 500, offline:true })
  page.setDefaultTimeout(5000)
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  page.on('request', r => { if (!r.url().startsWith('file:')) errors.push(r.url()) })
  await page.goto(url)
  await page.waitForFunction(() => document.querySelector('video').readyState >= 3 && [...document.images].every(image => image.naturalWidth))
  assert.equal(await page.locator('#list button').count(), 3)
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  if (process.env.SHOTS) await page.screenshot({path:resolve(process.env.SHOTS, 'offline-' + width + '.jpg'),fullPage:true})
  await page.goto(url + '#moon')
  await page.waitForSelector('h2:text("月光下的星湖")')
  const click = selector => width < 500 ? page.tap(selector) : page.click(selector)
  await click('#save')
  await click('#like')
  await page.fill('input', '山')
  assert.equal(await page.locator('#list button').count(), 2)
  await click('#next')
  await page.waitForFunction(() => document.querySelector('video').currentTime > 0)
  assert.equal(new URL(page.url()).hash, '#dawn')
  await click('#saved')
  assert.ok(await page.isDisabled('#next'))
  await page.fill('input', '')
  await page.locator('#list button').press('Enter')
  assert.equal(await page.getAttribute('#like','aria-pressed'), 'true')
  await click('#save')
  assert.match(await page.textContent('[role=status]'), /还没有收藏/)
  await page.reload()
  assert.equal(await page.textContent('h2'), '月光下的星湖')
  assert.equal(await page.getAttribute('#like','aria-pressed'), 'false')
  assert.deepEqual(errors, [])
  await page.close()
  console.log('offline OK', width)
}

async function main() {
  const browser = await chromium.launch(process.env.CHROME_BIN
    ? { executablePath:process.env.CHROME_BIN } : { channel:'chrome' })
  try {
    await test(browser, 1366, 850)
    await test(browser, 390, 844)
    await test(browser, 320, 640)
  } finally { await browser.close() }
}
main().catch(e => { console.error(e); process.exitCode = 1 })
