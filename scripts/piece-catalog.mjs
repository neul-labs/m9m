// Release-time refresh only. Fetch public contracts, never install packages.
import { mkdirSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'
const cache = process.argv[2]
if (!cache) throw Error('Pass a scratch directory for resumable requests')
mkdirSync(cache, { recursive: true })
const base = 'https://cloud.activepieces.com/api/v1/pieces'
async function get(url) {
  for (let n = 0; n < 5; n++) {
    try {
      const result = await fetch(url, { signal: AbortSignal.timeout(30000) })
      if (result.ok) return await result.json()
      await result.body?.cancel()
      if (result.status === 429)
        await delay(Math.max(10, Number(result.headers.get('retry-after')) || 10) * 1000)
      throw Error(`HTTP ${result.status}`)
    } catch (e) {
      if (n === 4) throw e
      await delay(1000 * 2 ** n)
    }
  }
}
const list = (await get(base)).filter(
  (p) => !p.deprecated && p.packageType === 'REGISTRY' && p.pieceType === 'OFFICIAL',
)
const pieces = {}
function operations(ops, trigger) {
  return Object.entries(ops)
    .map(([id, op]) => {
      if (typeof op.displayName !== 'string' || !id) throw Error('Missing operation label')
      const props = Object.entries(op.props ?? {})
        .filter(([, p]) => p.type !== 'MARKDOWN')
        .map(([key, p]) => [key, p.type, p.required ? 1 : 0, p.displayName || key])
      return [id, op.displayName, props, trigger ? op.type : op.requireAuth ? 1 : 0]
    })
    .sort(([a], [b]) => a.localeCompare(b, 'en'))
}
const jobs = [...list]
const failed = []
async function worker() {
  while (jobs.length) {
    const item = jobs.shift()
    const id = item.name.replace(/^@activepieces\/piece-/, '').replace(/^@activepieces\//, 'legacy-')
    if (!/^[a-z0-9-]+$/.test(id) || !/^\d+\.\d+\.\d+$/.test(item.version)) throw Error(item.name)
    const file = join(cache, `${id}-${item.version}.json`)
    try {
      if (!existsSync(file)) {
        const p = await get(`${base}/${item.name}?version=${item.version}`)
        if (p.name !== item.name || p.version !== item.version) throw Error('unexpected version')
        const row = {
          name: p.name,
          version: p.version,
          label: p.displayName,
          actions: operations(p.actions, false),
          triggers: operations(p.triggers, true),
        }
        writeFileSync(file, JSON.stringify(row))
        await delay(350)
      }
      pieces[id] = JSON.parse(readFileSync(file))
    } catch (e) {
      failed.push([id, e.message])
    }
  }
}
await Promise.all(Array.from({ length: 4 }, worker))
if (failed.length || Object.keys(pieces).length !== list.length)
  throw Error(JSON.stringify([failed.length, failed.slice(0, 12)]))
const keys = Object.keys(pieces).sort()
const rows = keys.map((key) => JSON.stringify([key, pieces[key]]))
writeFileSync(new URL('../internal/migration/pieces.ndjson', import.meta.url), rows.join('\n') + '\n')
console.log(
  'Compiled',
  keys.length,
  'pieces',
  keys.reduce((n, k) => n + pieces[k].actions.length, 0),
  'actions',
  keys.reduce((n, k) => n + pieces[k].triggers.length, 0),
  'triggers',
)
