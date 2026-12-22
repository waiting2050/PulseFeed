// Offline checks for repository links and the Gin groups in router.go.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, existsSync } from 'node:fs'

const root = new URL('../', import.meta.url)
const read = name => readFileSync(new URL(name, root), 'utf8')

test('README links to local files and explicit navigation anchors resolve', () => {
  const markdown = read('README.md')
  const ids = new Set([...markdown.matchAll(/<a id="([^"]+)"/g)].map(match => match[1]))
  const missing = []
  for (const [, link] of markdown.matchAll(/(?:\]\(|(?:src|href)=")([^)"\s]+)/g)) {
    if (link.startsWith('#')) {
      if (!ids.has(link.slice(1))) missing.push(link)
    } else if (!/^[a-z]+:/i.test(link)) {
      const [path, anchor] = link.split('#')
      if (!existsSync(new URL(path, root)) ||
          (anchor && !read(path).includes('id="' + anchor + '"'))) {
        missing.push(link)
      }
    }
  }
  assert.deepEqual(missing, [])
})

test('course and setup links resolve relative to each guide', () => {
  for (const name of ['docs/local-setup.md', 'docs/interaction-lab.md']) {
    const file = new URL(name, root)
    const content = read(name)
    for (const [, link] of content.matchAll(/\]\(([^)]+)\)/g)) {
      if (link.startsWith('#')) assert.ok(content.includes('id="' + link.slice(1) + '"'), link)
      else if (!/^[a-z]+:/i.test(link)) assert.ok(existsSync(new URL(link, file)), link)
    }
  }
})

test('documented API and internal methods match the registered Gin routes', () => {
  const source = read('apps/api/internal/interfaces/http/router/router.go')
  const prefixes = new Map([['engine', '']])
  const routes = []
  // Track named groups, including the authenticated subgroup with an empty suffix.
  for (const line of source.split('\n')) {
    const group = line.match(/^\s*(\w+) := (\w+)\.Group\("([^"]*)"/)
    if (group && prefixes.has(group[2])) {
      prefixes.set(group[1], prefixes.get(group[2]) + group[3])
    }
    const endpoint = line.match(/^\s*(\w+)\.(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\("([^"]+)"/)
    if (!endpoint || !prefixes.has(endpoint[1])) continue
    const path = prefixes.get(endpoint[1]) + endpoint[3]
    if (/^\/(api|internal)\//.test(path)) routes.push(endpoint[2] + ' ' + path)
  }
  const snapshot = read('docs/routes-snapshot.md')
  const rows = [...snapshot.matchAll(/^\|\s*([A-Z]+)\s*\|\s*`(\/(?:api|internal)\/[^`]+)`/gm)]
  assert.ok(routes.length > 0)
  assert.deepEqual(rows.map(([, method, path]) => method + ' ' + path).sort(), routes.sort())
})
