import { chromium } from 'playwright-core'
import assert from 'node:assert/strict'
import path from 'node:path'
import fs from 'node:fs'

const base = 'http://127.0.0.1:' + process.argv[2]
const dir = process.argv[3]
const browser = await chromium.launch({ executablePath: process.env.CHROME_BIN, headless: true })
try {
  const page = await browser.newPage({ serviceWorkers: 'block', locale: 'zh-CN' })
  page.setDefaultTimeout(12000)
  await page.route('**/*', async route => {
    const url = new URL(route.request().url())
    if (url.origin !== base) return route.abort()
    if (url.pathname.startsWith('/api/')) return route.continue()
    const file = path.resolve(dir, '.' + url.pathname)
    if (file.startsWith(dir + path.sep) && fs.existsSync(file) && fs.statSync(file).isFile()) {
      return route.fulfill({ path: file })
    }
    return route.fulfill({ path: path.join(dir, 'index.html') })
  })
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  page.on('response', response => {
    if (response.status() < 400) return
    const url = new URL(response.url())
    errors.push(response.status() + ' ' + url.pathname)
  })
  await page.goto(base + '/login')
  await page.locator('input[placeholder="owner@example.com"]').fill('bootstrap@example.org')
  await page.locator('input[type=password]').fill(process.env.FIXTURE_PASS)
  await page.locator('button[type=submit]').click()
  await page.waitForURL('**/app/**')
  for (const [route, expected] of [
    ['overview', '本月支出分类'],
    ['admin/users', 'bootstrap@example.org'],
    ['settings/devices', 'BeeCount Web'],
    ['settings/health', 'connected'],
    ['transactions', '暂无数据'],
    ['admin/data-cleanup', '发现 0 项异常'],
    ['admin/backup', '远端配置'],
  ]) {
    const url = base + '/app/' + route
    await page.goto(url)
    await page.waitForLoadState('networkidle')
    assert.equal(page.url(), url)
    assert.ok((await page.locator('body').innerText()).includes(expected), route)
    console.log('PASS', route)
  }
  assert.deepEqual(errors, [])
} finally {
  await browser.close()
}
