// Build only the tour. A production bundle, environment files and cookies are unnecessary.
const { chromium } = require('playwright-core')
const { copyFileSync, mkdirSync, mkdtempSync, readdirSync } = require('node:fs')
const { tmpdir } = require('node:os')
const { resolve, join } = require('node:path')
const assert = require('node:assert/strict')

const files = ['index.html', ...['dawn','dusk','moon'].flatMap(id => [id + '.mp4', id + '.jpg'])]
const root = mkdtempSync(join(tmpdir(), 'pulsefeed-'))
const site = join(root, 'PulseFeed')
mkdirSync(site)
for (const file of files) copyFileSync(resolve(__dirname, '../../../scripts/demo', file), join(site, file))
assert.deepEqual(readdirSync(site).sort(), [...files].sort())

async function check(browser, origin, width) {
  const page = await browser.newPage({
    viewport: { width, height: 844 }, hasTouch: width < 600,
    permissions: [], serviceWorkers: 'block',
  })
  page.setDefaultTimeout(10000)
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  await page.addInitScript(() => {
    for (const key of ['localStorage', 'sessionStorage', 'indexedDB']) {
      Object.defineProperty(window, key, { get() { throw new DOMException('Denied', 'SecurityError') } })
    }
  })
  const base = origin + '/PulseFeed/'
  const allowed = new Set([base, ...files.map(file => base + file)])
  await page.route('**/*', route => {
    const req = route.request()
    if (!allowed.has(req.url().split('#')[0]) || req.method() !== 'GET' || req.headers().authorization) {
      errors.push(req.url())
      return route.abort()
    }
    return route.continue()
  })
  await page.goto(base + '#moon')
  await page.waitForFunction(() => document.querySelector('video').readyState >= 2 &&
    [...document.images].every(i => i.naturalWidth))
  assert.equal(await page.textContent('h2'), '月光下的星湖')
  assert.match(await page.textContent('body'), /均为模拟/)
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
  const click = selector => width < 600 ? page.tap(selector) : page.click(selector)
  await click('#save')
  await click('#next')
  await page.waitForFunction(() => document.querySelector('video').currentTime > 0)
  assert.equal(page.url(), base + '#dawn')
  await page.reload()
  assert.equal(await page.textContent('h2'), '晨光穿过山谷')
  await click('#saved')
  assert.equal(await page.locator('#list button').count(), 0)
  assert.deepEqual(errors, [])
  await page.close()
  console.log('Subpath preview passed', width)
}

async function main() {
  const { preview } = await import('vite')
  const server = await preview({ configFile: false, publicDir: false, appType: 'mpa',
    build: { outDir: root }, preview: { host: '127.0.0.1', port: 0 } })
  let browser
  try {
    browser = await chromium.launch(process.env.CHROME_BIN
      ? { executablePath: process.env.CHROME_BIN } : { channel: 'chrome' })
    for (const width of [1366, 390]) await check(browser, 'http://127.0.0.1:' + server.httpServer.address().port, width)
    console.log('Verified static site:', site)
    if (process.env.GITHUB_OUTPUT) require('node:fs').appendFileSync(process.env.GITHUB_OUTPUT, 'site=' + site + '\n')
  } finally {
    await browser?.close()
    server.httpServer.close()
  }
}
main().catch(error => { console.error(error); process.exitCode = 1 })
