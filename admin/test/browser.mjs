import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { chromium } from 'playwright-core'
import { mkdir } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const {
  RUNBOX_TEST_ADMIN_URL: base,
  RUNBOX_TEST_ADMIN_TOKEN: admin,
  RUNBOX_TEST_ROLE: role,
  RUNBOX_TEST_JOIN: credential,
  RUNBOX_CHROME: executablePath,
} = process.env
if (!base?.startsWith('https://127.0.0.1:') || !admin || !credential)
  throw new Error('Use tests/integration/test_admin.py')
const out = join(tmpdir(), 'runbox-admin-screens')
await mkdir(out, { recursive: true })
const browser = await chromium.launch({
  headless: true,
  executablePath,
  channel: executablePath ? undefined : 'chrome',
})
try {
  const ctx = await browser.newContext({
    ignoreHTTPSErrors: true,
    locale: 'zh-CN',
    viewport: { width: 1440, height: 940 },
  })
  const page = await ctx.newPage()
  const errors = []
  let leaked = false
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {
      value: {
        writeText: async (text) => {
          window.copied = text
        },
      },
    })
  })
  page.setDefaultTimeout(12500)
  page.on('pageerror', (err) => {
    errors.push(err.name)
    console.error('Browser error', err.name, err.message.slice(0, 90))
  })
  page.on('request', (req) => {
    if (
      !req.url().startsWith(base + '/') ||
      req.url().includes(admin) ||
      req.url().includes(credential)
    )
      leaked = true
  })
  page.on('response', (res) => {
    if (res.status() >= 400 && res.status() !== 401)
      console.error('HTTP', res.status(), new URL(res.url()).pathname)
  })
  const click = async (name, root = page) => root.getByRole('button', { name, exact: true }).click()
  const tab = async (name, root = page) => root.getByRole('tab', { name, exact: true }).click()
  const chooseOption = async (comboLocator, optionText) => {
    await comboLocator.click()
    await page.getByRole('option', { name: optionText }).first().click()
  }
  const nav = async (name) => page.getByRole('link', { name, exact: true }).first().click()
  const screen = async (name) =>
    page.screenshot({ path: join(out, role + '-' + name + '.png'), animations: 'disabled' })
  const dlg = page.locator('[role="dialog"], [role="alertdialog"]').last()
  const heading = async (name) => page.getByRole('heading', { name, exact: true }).first().waitFor()
  await page.goto(base)
  await heading('登录 Runbox 管理台')
  await page.evaluate(() => document.fonts.ready)
  await screen('login')
  await page.locator('#credential').fill(admin)
  await click('登录')
  await heading('运行概览')
  await page.getByText('实时更新', { exact: true }).waitFor()
  await page.locator('.recharts-surface').first().waitFor()
  await page.mouse.move(1, 1)
  if (role === 'controller') {
    await page.waitForFunction(
      () => document.querySelectorAll('.recharts-xAxis .recharts-cartesian-axis-tick').length >= 3
    )
  }
  await screen('overview')
  assert.ok(
    (await ctx.cookies()).some(
      (c) => c.name === '__Host-runbox' && c.secure && c.httpOnly && c.sameSite === 'Strict'
    )
  )
  await page.reload()
  await heading('运行概览')
  console.log(role, 'login, SSE and session restoration passed')
  if (role === 'controller') {
    await nav('运行负载')
    await tab('工作区与身份')
    await chooseOption(page.getByRole('combobox', { name: '命名空间' }), 'acme')
    await page.getByRole('columnheader', { name: '节点', exact: true }).first().waitFor()
    await page.locator('table').first().locator('tbody tr').nth(2).waitFor()
    await screen('identities')
    await click('命名空间策略')
    const upload = dlg.locator('#policy-max_upload_bytes')
    await upload.fill('65536')
    await click('保存策略', dlg)
    await page.getByText('已保存，等待节点确认。').first().waitFor()
    await dlg.getByText('64 KiB', { exact: true }).waitFor()
    await screen('policy')
    await click('关闭', dlg)
    await page.getByRole('button', { name: '身份策略', exact: true }).first().click()
    await dlg.getByText('64 KiB', { exact: true }).waitFor()
    assert.equal(await upload.inputValue(), '')
    await click('关闭', dlg)
    await click('命名空间策略')
    await upload.fill('')
    await click('保存策略', dlg)
    await page.getByText('已保存，等待节点确认。').first().waitFor()
    await click('恢复上次策略', dlg)
    await page.waitForFunction(
      () => document.querySelector('#policy-max_upload_bytes')?.value === '65536'
    )
    await click('恢复上次策略', dlg)
    await page.waitForFunction(
      () => document.querySelector('#policy-max_upload_bytes')?.value === ''
    )
    await click('关闭', dlg)
    console.log('controller namespace policy, identity inheritance and restoration passed')
    await tab('后台任务')
    await heading('后台任务')
    await page.getByText('other', { exact: true }).waitFor()
    const scoped = page.getByRole('row').filter({ hasText: 'acme' })
    await scoped.getByRole('button', { name: '停止', exact: true }).first().click()
    await click('停止任务', dlg)
    await page.getByText('已取消', { exact: true }).first().waitFor()
    await screen('tasks')
    console.log('controller tenant view, Worker ownership and remote task stop passed')
    await nav('集群节点')
    await page.getByText('待审批', { exact: true }).waitFor()
    await screen('nodes')
    await click('批准')
    await click('批准节点', dlg)
    await page.getByText('已就绪', { exact: true }).nth(1).waitFor()
    await click('添加 Worker')
    await chooseOption(dlg.getByRole('combobox', { name: '启动方式' }), 'Docker')
    await dlg.locator('input[type=url]').fill('https://worker-03.example.com')
    await screen('add')
    await click('生成加入命令')
    await page.locator('pre.command').waitFor()
    const command = await page.locator('pre.command').textContent()
    assert.ok(
      command.includes(credential) &&
        !command.includes(admin) &&
        command.includes('https://controller:8099')
    )
    await click('复制命令')
    assert.ok(
      await page.evaluate(() => window.copied === document.querySelector('pre.command').textContent)
    )
    await page.evaluate(() => delete window.copied)
    await click('关闭', dlg)
    assert.equal(await page.locator('pre.command').count(), 0)
    await click('添加 Worker')
    await chooseOption(dlg.getByRole('combobox', { name: '启动方式' }), 'Docker')
    await dlg.getByRole('checkbox').click()
    await click('生成加入命令')
    const injected = await page.locator('pre.command').textContent()
    assert.ok(!injected.includes(credential) && injected.includes('-e RUNBOX_JOIN_TOKEN'))
    await click('关闭', dlg)
    await click('添加 Worker')
    const endpoint = process.env.RUNBOX_TEST_ENDPOINT
    const container = process.env.RUNBOX_TEST_CONTAINER
    assert.match(container, /^[a-f0-9]{64}$/)
    assert.match(endpoint, /^https:\/\/127\.0\.0\.1:\d+$/)
    assert.match(credential, /^(?:rbj_[A-Za-z0-9_-]{16,}|[0-9a-f]{64})$/)
    await dlg.locator('input[type=url]').fill(endpoint)
    await chooseOption(dlg.getByRole('combobox', { name: '启动方式' }), '直接启动 runboxd')
    await click('生成加入命令')
    const native = await page.locator('pre.command').textContent()
    const expected = [
      'RUNBOX_CONTROLLER_URL=https://controller:8099',
      'RUNBOX_ADVERTISE_URL=' + endpoint,
      "RUNBOX_JOIN_TOKEN='" + credential + "'",
      'RUNBOX_ROOT=/workspace',
      'runboxd --role=worker',
    ].join(' \\\n  ')
    assert.ok(native === expected)
    const worker = spawn('docker', ['exec', '-i', container, 'sh', '-s'], {
      stdio: ['pipe', 'ignore', 'ignore'],
    })
    worker.stdin.end(native + '\n')
    worker.unref()
    await dlg.getByText('待审批', { exact: true }).waitFor()
    await click('关闭', dlg)
    await click('批准')
    await click('批准节点', dlg)
    await page.getByText('已就绪', { exact: true }).nth(2).waitFor()
    console.log('generated native command joined third Worker, tracked and approved')
    const second = await ctx.newPage()
    second.setDefaultTimeout(15000)
    await second.goto(base + '/#nodes')
    await click('添加 Worker', second)
    await click('生成加入命令', second)
    await second.locator('pre.command').waitFor()
    assert.ok((await second.locator('pre.command').textContent()).includes(credential))
    await click('加入设置')
    await click('显示原文')
    await page.locator('.secret-output').waitFor()
    await click('轮换')
    await click('轮换 Join Token', dlg)
    await page.locator('.secret-output').waitFor({ state: 'detached' })
    await click('关闭', dlg)
    await second.locator('pre.command').waitFor({ state: 'detached' })
    assert.equal(await second.getByText(credential, { exact: true }).count(), 0)
    await second.close()
    console.log('controller approval, join commands, copy and cross-tab rotation passed')
  } else {
    await nav('运行负载')
    await tab('工作区与身份')
    await chooseOption(page.getByRole('combobox', { name: '命名空间' }), 'acme')
    await page.locator('table').first().waitFor()
    await tab('后台任务')
    await heading('后台任务')
    await click('停止')
    await click('停止任务', dlg)
    await page.getByText('已取消', { exact: true }).waitFor()
    await tab('全局容量与清理')
    await page.locator('#max_queue').fill('13')
    await click('保存更改')
    await page.getByText('配置已生效。').waitFor()
    await screen('settings')
    await click('恢复上次配置')
    await page.waitForFunction(() => document.querySelector('#max_queue')?.value === '')
    console.log('standalone namespace, task stop, settings and rollback passed')
  }
  await nav('分组与令牌')
  await click('新建业务分组')
  await dlg.locator('#group-name').fill('bi-test')
  await click('创建分组并签发令牌', dlg)
  await page.locator('.secret-output').waitFor()
  const issuedSecret = (await page.locator('.secret-output code').textContent())?.trim() ?? ''
  assert.match(issuedSecret, /^rb_[0-9a-f]{8}_/)
  await click('已保存')
  await page.locator('.secret-output').waitFor({ state: 'detached' })
  await tab('访问令牌')
  await click('签发访问令牌')
  await dlg.locator('#token-label').fill('unsaved')
  const extraGroup = dlg.getByRole('checkbox', { name: 'bi-test' })
  await extraGroup.waitFor()
  const initialChecked = await extraGroup.isChecked()
  await extraGroup.click()
  await chooseOption(dlg.locator('#token-role'), '超级管理员')
  await extraGroup.waitFor({ state: 'detached' })
  await chooseOption(dlg.locator('#token-role'), '仅接口调用')
  assert.equal(await extraGroup.isChecked(), !initialChecked)
  await click('取消', dlg)
  await click('签发访问令牌')
  assert.equal(await dlg.locator('#token-label').inputValue(), '')
  assert.equal(await extraGroup.isChecked(), initialChecked)
  assert.match(await dlg.locator('#token-role').innerText(), /分组管理员/)
  await click('取消', dlg)
  await page.getByText(issuedSecret.slice(0, 11), { exact: true }).first().waitFor()
  await page.getByRole('button', { name: '轮换', exact: true }).first().click()
  await click('生成新令牌', dlg)
  await page.locator('.secret-output').waitFor()
  await click('已保存')
  await page.locator('.secret-output').waitFor({ state: 'detached' })
  await page.getByText('宽限期', { exact: true }).first().waitFor()
  await screen('tokens-grace')
  await page.getByRole('button', { name: '撤销', exact: true }).first().click()
  await click('撤销访问令牌', dlg)
  await page.getByText('已撤销', { exact: true }).first().waitFor()
  await tab('审计记录')
  await page.getByText('token.revoke', { exact: true }).first().waitFor()
  await page.getByTitle('深色模式').click()
  await page.getByTitle('Switch to English').click()
  await page.getByRole('menuitemradio', { name: 'English' }).click()
  await heading('Audit Log')
  await screen('audit-dark')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.locator('[data-slot=sidebar-trigger]').click()
  await nav('Overview')
  await heading('Overview')
  await page.locator('.recharts-surface').first().waitFor()
  await screen('mobile')
  assert.ok(await page.evaluate(() => document.body.scrollWidth <= innerWidth))
  const storage = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
  assert.ok(
    !storage.includes(credential) && !storage.includes(admin) && !leaked && errors.length === 0
  )
  await page.locator('[data-slot=sidebar-trigger]').click()
  await click('Sign out')
  await heading('Sign in to Runbox Admin')
  assert.ok(!(await ctx.cookies()).some((c) => c.name === '__Host-runbox'))
  console.log(
    role,
    'group + rb_ token create/rotate/revoke, audit, dark mode, English, mobile and sign-out passed'
  )
  await page.setViewportSize({ width: 1280, height: 850 })
  await page.locator('#credential').fill(process.env.RUNBOX_TEST_READONLY)
  await click('Sign in')
  await heading('Resource settings')
  assert.ok(await page.locator('#max_queue').isDisabled())
  assert.equal(await page.getByRole('button', { name: 'Save changes' }).count(), 0)
  assert.equal(await page.getByRole('link', { name: 'Groups & Tokens', exact: true }).count(), 0)
  await click('Sign out')
  await heading('Sign in to Runbox Admin')
  console.log(role, 'read-only login after account switch and permission-based navigation passed')
  if (role === 'controller') {
    await page.locator('#credential').fill(process.env.RUNBOX_TEST_TENANT)
    await click('Sign in')
    await nav('Overview')
    await page.getByText('Live', { exact: true }).waitFor()
    await page.getByText('acme', { exact: true }).first().waitFor()
    assert.equal(await page.getByRole('link', { name: 'Nodes', exact: true }).count(), 0)
    await nav('Workloads')
    await tab('Workspaces')
    assert.equal(await page.getByRole('button', { name: 'Default policy' }).count(), 0)
    await chooseOption(page.getByRole('combobox', { name: 'Namespace' }), 'acme')
    await click('Namespace policy')
    await dlg.locator('#policy-max_upload_bytes').waitFor()
    assert.ok(await dlg.locator('#policy-max_upload_bytes').isDisabled())
    assert.equal(await dlg.getByRole('button', { name: 'Save policy' }).count(), 0)
    await click('Close', dlg)
    await tab('Background Jobs')
    await heading('Jobs')
    await page.getByRole('columnheader', { name: 'Worker', exact: true }).waitFor()
    await page.locator('tbody tr').nth(3).waitFor()
    await page.getByText('running', { exact: true }).first().waitFor()
    assert.equal(await page.locator('tbody tr').count(), 4)
    assert.equal(await page.getByText('other', { exact: true }).count(), 0)
    assert.equal(await page.getByRole('button', { name: 'Stop', exact: true }).count(), 0)
    assert.ok(!leaked && errors.length === 0)
    await click('Sign out')
    await heading('Sign in to Runbox Admin')
    console.log('tenant observer SSE, scoped job list and restricted controls passed')
  }
} finally {
  await browser.close()
}
