// Run from the Compose directory, or set COMPOSE_FILE and COMPOSE_PROJECT_NAME.
// Print only a bounded list of candidates. No media is opened or deleted.
import { execFileSync } from 'node:child_process'
import { pathToFileURL } from 'node:url'

const references = `
SELECT video_url FROM pf_clips
UNION ALL SELECT cover_url FROM pf_clips
UNION ALL SELECT avatar_url FROM pf_user_profiles
UNION ALL SELECT url FROM pf_upload_sessions
UNION ALL SELECT cover_url FROM pf_upload_sessions;
`

export function inventory(listing, urls, now) {
  const used = new Set()
  for (const raw of urls.split(/\r?\n/)) {
    if (!raw || raw === 'NULL') continue
    const path = decodeURIComponent(new URL(raw, 'http://localhost/').pathname)
    if (path.startsWith('/uploads/')) used.add(path)
  }
  const report = { referenced: 0, recent: 0, candidates: 0, bytes: 0, sample: [] }
  for (const line of listing.split(/\r?\n/)) {
    if (!line) continue
    const match = /^(\d+) (\d+) \/app(\/uploads\/(?:video|cover|avatar)\/[\w.-]+)$/.exec(line)
    if (!match) throw new Error('Unexpected media metadata, check upload paths before continuing')
    const [, modified, size, path] = match
    if (used.has(path)) report.referenced++
    else if (now - Number(modified) < 7 * 86400) report.recent++
    else {
      report.candidates++
      report.bytes += Number(size)
      if (report.sample.length < 20) report.sample.push(path)
    }
  }
  return report
}

function inspect() {
  const run = (args, input) => execFileSync('docker', ['compose', 'exec', '-T', ...args],
    { encoding: 'utf8', input, timeout: 60000, maxBuffer: 32 * 1024 * 1024 })
  const listing = run(['api', 'sh', '-ec', `
    for dir in /app/uploads/video /app/uploads/cover /app/uploads/avatar; do
      if [ -d "$dir" ]; then
        find "$dir" -maxdepth 1 -type f -exec stat -c '%Y %s %n' '{}' +
      fi
    done
  `])
  const urls = run(['mysql', 'sh', '-ec',
    'MYSQL_PWD="$MYSQL_PASSWORD" mysql --batch --skip-column-names -u "$MYSQL_USER" "$MYSQL_DATABASE"'], references)
  return inventory(listing, urls, Math.floor(Date.now() / 1000))
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  console.log(JSON.stringify(inspect(), null, 2))
}
