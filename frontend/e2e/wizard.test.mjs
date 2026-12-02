import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { chromium } from 'playwright-core'

const E2E_URL = process.env.E2E_URL
const PROJECT_ROOT = process.env.E2E_PROJECT_ROOT
const FAKE_LOG = process.env.E2E_FAKE_LOG
const ARTIFACTS = process.env.E2E_ARTIFACTS || path.join(process.cwd(), 'e2e-artifacts')
const PROJECT_NAME = 'demo-e2e'
const MODE = process.env.E2E_MODE || 'host'
const SYSTEMD_LOG = process.env.E2E_SYSTEMD_LOG

function firstExisting(paths) {
  return paths.find((candidate) => candidate && fs.existsSync(candidate)) || ''
}

function findChrome() {
  const homes = [process.env.ORIG_HOME, os.homedir()].filter(Boolean)
  const cacheCandidates = []
  for (const home of homes) {
    const base = path.join(home, '.agent-browser', 'browsers')
    if (!fs.existsSync(base)) continue
    for (const entry of fs.readdirSync(base).sort().reverse()) {
      cacheCandidates.push(path.join(base, entry, 'chrome'))
    }
  }
  return firstExisting([
    process.env.CHROME_PATH,
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    ...cacheCandidates,
  ])
}

let browser
let page

before(async () => {
  if (!E2E_URL) return
  const executablePath = findChrome()
  if (!executablePath) {
    throw new Error('未找到 Chrome；请设置 CHROME_PATH，或先执行 agent-browser install')
  }
  browser = await chromium.launch({
    executablePath,
    headless: true,
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  })
  page = await browser.newPage({ viewport: { width: 1280, height: 900 } })
  page.setDefaultTimeout(12000)
})

after(async () => {
  await browser?.close()
})

test(`新建项目 → 自动保存 → 构建 → 测试运行 → 导出（${MODE}）`, { skip: !E2E_URL ? 'E2E_URL 未设置' : false }, async () => {
  assert.ok(PROJECT_ROOT, 'E2E_PROJECT_ROOT 未设置')
  assert.ok(FAKE_LOG, 'E2E_FAKE_LOG 未设置')
  fs.mkdirSync(ARTIFACTS, { recursive: true })

  try {
    await page.goto(E2E_URL, { waitUntil: 'domcontentloaded' })
    await page.getByRole('button', { name: '新建项目', exact: true }).waitFor()

    await page.getByRole('button', { name: '新建项目', exact: true }).click()
    await page.locator('#new-project-name').fill(PROJECT_NAME)
    await page.getByRole('button', { name: '创建项目', exact: true }).click()

    const description = page.locator('#pkg-desc')
    await description.waitFor()
    await description.fill('e2e 自动保存')
    // The wizard debounces disk writes by 400ms.
    await page.waitForTimeout(900)

    const yamlPath = path.join(PROJECT_ROOT, PROJECT_NAME, 'linglong.yaml')
    const yaml = fs.readFileSync(yamlPath, 'utf8')
    assert.match(yaml, /description:\s*e2e 自动保存/)

    const next = page.getByRole('button', { name: '下一步', exact: true })
    await next.click()
    await page.getByText('构建环境', { exact: true }).first().waitFor()
    await next.click()

    const main = page.locator('main')
    const buildButton = main.getByRole('button', { name: '构建', exact: true })
    await buildButton.waitFor()
    await buildButton.click()
    await page.getByText('构建完成', { exact: false }).first().waitFor({ timeout: 15000 })
    assert.match(fs.readFileSync(FAKE_LOG, 'utf8'), /args=build -f linglong\.yaml/)

    await next.click()
    const runButton = main.getByRole('button', { name: '测试运行', exact: true })
    await runButton.waitFor()
    await runButton.click()
    await page.getByText('运行完成', { exact: false }).first().waitFor({ timeout: 15000 })

    const exportButton = main.getByRole('button', { name: '导出', exact: true })
    await exportButton.waitFor()
    await page.waitForFunction(() => {
      const root = document.querySelector('main')
      return [...(root?.querySelectorAll('button') ?? [])].some(
        (button) => button.textContent.trim() === '导出' && !button.disabled,
      )
    })
    await exportButton.click()
    await page.getByText('导出调用完成', { exact: false }).first().waitFor({ timeout: 15000 })
    assert.match(fs.readFileSync(FAKE_LOG, 'utf8'), /args=export -f linglong\.yaml/)

    if (MODE === 'linglong') {
      assert.ok(SYSTEMD_LOG, 'E2E_SYSTEMD_LOG 未设置')
      const systemd = fs.readFileSync(SYSTEMD_LOG, 'utf8')
      assert.match(systemd, /host-run\.sh/)
      assert.match(systemd, /build/)
      assert.match(systemd, /export/)
    } else if (SYSTEMD_LOG && fs.existsSync(SYSTEMD_LOG)) {
      assert.equal(fs.readFileSync(SYSTEMD_LOG, 'utf8').trim(), '')
    }

    await page.getByRole('button', { name: '首页', exact: true }).click()
    await page.getByText('最近项目', { exact: true }).waitFor()
    await page.getByText(PROJECT_NAME, { exact: true }).first().waitFor()
    await page.getByText('org.example.demo', { exact: true }).first().waitFor()
    await page.getByText('e2e 自动保存', { exact: true }).first().waitFor()
  } catch (error) {
    if (page) {
      const screenshot = path.join(ARTIFACTS, 'wizard-failure.png')
      await page.screenshot({ path: screenshot, fullPage: true }).catch(() => {})
      console.error(`失败截图：${screenshot}`)
    }
    throw error
  }
})
