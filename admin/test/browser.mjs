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
  RUNBOX_TEST_FILE_NODE: worker,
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
      (!req.url().startsWith(base + '/') &&
        !(
          worker &&
          req.url().startsWith(worker + '/v1/path?') &&
          !req.headers().authorization &&
          !req.headers()['x-csrf-token']
        )) ||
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
  await page.getByText('执行成功率', { exact: true }).first().waitFor()
  await click('查看实时负载')
  await heading('实时负载')
  await click('查看执行历史')
  await click('近 1 小时')
  await click('只看未成功')
  await page.getByText('退出码 7', { exact: true }).first().waitFor()
  await click('全部')
  await click('近 24 小时')
  await screen('overview')
  await nav('沙箱管理')
  await heading('沙箱管理')
  await screen('sandboxes')
  await nav('运行概览')
  assert.ok(
    (await ctx.cookies()).some(
      (c) => c.name === '__Host-runbox' && c.secure && c.httpOnly && c.sameSite === 'Strict'
    )
  )
  await page.reload()
  await heading('运行概览')
  console.log(role, 'login, SSE and session restoration passed')
  if (role === 'controller') {
    await nav('工作区管理')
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
    await page.getByRole('button', { name: '工作区策略', exact: true }).first().click()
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
    await page.getByRole('button', { name: '查看文件', exact: true }).first().click()
    const data = Buffer.alloc(2 * 1024 * 1024 + 37, 123)
    const uploadRequest = page.waitForRequest(
      (req) => req.method() === 'PUT' && req.url().startsWith(worker + '/v1/path?')
    )
    await page.locator('input[type=file]').setInputFiles({
      name: 'cluster.bin',
      mimeType: 'application/octet-stream',
      buffer: data,
    })
    const headers = await (await uploadRequest).allHeaders()
    assert.ok(!headers.authorization && !headers.cookie && !headers['x-csrf-token'])
    const direct = page.waitForEvent('download')
    await click('下载 cluster.bin')
    const file = await direct
    assert.ok(file.url().startsWith(worker + '/v1/path?'))
    let received = 0
    for await (const chunk of await file.createReadStream()) received += chunk.length
    assert.equal(received, data.length)
    console.log('Cross-origin Worker upload and browser download passed')
    await nav('任务管理')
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
    const workerProcess = spawn('docker', ['exec', '-i', container, 'sh', '-s'], {
      stdio: ['pipe', 'ignore', 'ignore'],
    })
    workerProcess.stdin.end(native + '\n')
    workerProcess.unref()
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
    await nav('工作区管理')
    await chooseOption(page.getByRole('combobox', { name: '命名空间' }), 'acme')
    await page.locator('table').first().waitFor()
    await page.getByRole('button', { name: '查看文件', exact: true }).first().click()
    await click('samples')
    await click('nested')
    await page.getByText('readme.txt', { exact: true }).first().waitFor()
    assert.equal(await dlg.count(), 0)
    await screen('directory')
    await click('readme.txt')
    const lines = page.locator('.monaco-editor .view-lines').first()
    await lines.waitFor()
    await lines.click()
    await page.keyboard.press('Control+a')
    await page.keyboard.insertText('Runbox workspace')
    await page.getByText('有未保存的修改', { exact: true }).waitFor()
    await click('返回目录', dlg)
    await click('取消', dlg)
    await page.keyboard.press('Control+s')
    await page.getByText('已保存', { exact: true }).waitFor()
    await click('返回目录', dlg)
    await click('readme.txt')
    await lines.waitFor()
    assert.match(await lines.textContent(), /Runbox\s+workspace/)
    await click('example.py', dlg)
    await lines.waitFor()
    await page.waitForFunction(
      () =>
        new Set(
          Array.from(document.querySelectorAll('.view-lines span[class^=mtk]'), (v) => v.className)
        ).size >= 2
    )
    await lines.click()
    await page.keyboard.press('Control+End')
    await page.keyboard.insertText('# Runbox')
    await page.getByText('有未保存的修改', { exact: true }).waitFor()
    await screen('editor')
    await click('readme.txt', dlg)
    await click('取消', dlg)
    assert.ok((await lines.textContent()).includes('Runbox'))
    await click('保存文件', dlg)
    await page.getByText('已保存', { exact: true }).waitFor()
    await click('返回目录', dlg)
    const workspace = page.getByRole('region', { name: '文件管理', exact: true })
    const entry = (n) => workspace.getByRole('button', { name: n, exact: true })
    await click('修改时间', workspace)
    await workspace.getByRole('searchbox').fill('readm')
    assert.equal(await entry('example.py').count(), 0)
    await workspace.getByRole('searchbox').clear()
    await click('文件名', workspace)
    await click('新建文件夹')
    await page.locator('#entry-name').fill('reports')
    await click('确定', workspace)
    await entry('reports').waitFor()
    await click('新建文件')
    await page.locator('#entry-name').fill('draft.txt')
    await click('确定', workspace)
    await click('重命名 draft.txt')
    await page.locator('#entry-name').fill('notes.md')
    await click('确定', workspace)
    await entry('notes.md').waitFor()
    await workspace.locator('input[type=file]').setInputFiles({
      name: 'demo.bin',
      mimeType: 'application/octet-stream',
      buffer: Buffer.alloc(2 * 1024 * 1024 + 37, 123),
    })
    await entry('demo.bin').waitFor()
    const download = page.waitForEvent('download')
    await click('下载 demo.bin')
    const downloaded = await download
    assert.equal(downloaded.suggestedFilename(), 'demo.bin')
    let bytes = 0
    for await (const part of await downloaded.createReadStream()) bytes += part.length
    assert.equal(bytes, 2 * 1024 * 1024 + 37)
    for (const name of ['notes.md', 'demo.bin'])
      await workspace.getByRole('checkbox', { name: '选择 ' + name }).click()
    await page.mouse.move(1, 1)
    await page.locator('[data-sonner-toast]').last().waitFor({ state: 'detached' })
    await screen('files')
    await click('复制', workspace)
    await click('reports', workspace)
    await click('粘贴到此处', workspace)
    await entry('demo.bin').waitFor()
    await workspace.getByRole('checkbox', { name: '全选本页' }).click()
    await click('移动', workspace)
    await click('上一级', workspace)
    await entry('reports').waitFor()
    await click('上一级', workspace)
    await entry('nested').waitFor()
    await click('粘贴到此处', workspace)
    await entry('notes.md').waitFor()
    for (const name of ['notes.md', 'demo.bin'])
      await workspace.getByRole('checkbox', { name: '选择 ' + name }).click()
    await click('删除', workspace)
    await click('确认删除', dlg)
    await entry('notes.md').waitFor({ state: 'detached' })
    await click('根目录', workspace)
    await entry('samples').waitFor()
    await click('返回工作区', workspace)
    console.log(
      'Inline navigation, tree editor, upload/download, new, rename, copy, move and delete passed'
    )
    await nav('任务管理')
    await heading('后台任务')
    await click('停止')
    await click('停止任务', dlg)
    await page.getByText('已取消', { exact: true }).waitFor()
    await nav('资源配置')
    await page.locator('#max_queue').fill('13')
    await click('保存更改')
    await page.getByText('配置已生效。').waitFor()
    await screen('settings')
    await click('恢复上次配置')
    await page.waitForFunction(() => document.querySelector('#max_queue')?.value === '')
    console.log('standalone namespace, task stop, settings and rollback passed')
  }
  await nav('分组与令牌')
  await page.getByRole('button', { name: '共享目录', exact: true }).first().click()
  await heading('共享目录')
  await click('新建文件夹')
  await page.locator('#entry-name').fill('builtin')
  await click('确定', page.getByRole('region', { name: '文件管理', exact: true }))
  // Hold the first listing until navigation completes, as on a slow Worker.
  let allowListing
  const ready = new Promise((resolve) => {
    allowListing = resolve
  })
  const listingURL = '**/shared?path=builtin&offset=0'
  const firstListing = page.waitForRequest(listingURL)
  await page.route(
    listingURL,
    async (route) => {
      await ready
      await route.continue()
    },
    { times: 1 }
  )
  await click('builtin')
  await firstListing
  const input = page.locator('input[type=file]')
  try {
    assert.equal(await input.count(), 0)
  } finally {
    allowListing()
  }
  const uploaded = page.waitForResponse(
    (response) =>
      response.request().method() === 'PUT' &&
      new URL(response.url()).pathname.endsWith('/shared/file')
  )
  await input.setInputFiles({
    name: 'SKILL.md',
    mimeType: 'text/plain',
    buffer: Buffer.from('Shared skill'),
  })
  const upload = await uploaded
  assert.equal(upload.status(), 204)
  assert.equal(new URL(upload.url()).searchParams.get('path'), 'builtin/SKILL.md')
  await click('SKILL.md')
  const sharedLines = page.locator('.monaco-editor .view-lines').first()
  await sharedLines.waitFor()
  await page.waitForFunction(() =>
    /Shared\s+skill/.test(document.querySelector('.monaco-editor .view-lines')?.textContent ?? '')
  )
  await click('返回目录', dlg)
  await click('挂载当前目录')
  await page.getByLabel('工作区内路径').fill('skills')
  await click('保存挂载')
  await page.getByText('./skills', { exact: true }).waitFor()
  await screen('shared-files')
  await click('停用')
  await click('启用')
  await click('移除')
  await click('移除挂载', dlg)
  await page.getByText('./skills', { exact: true }).waitFor({ state: 'detached' })
  await click('返回分组')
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
  const issuedRow = page
    .getByRole('row')
    .filter({ hasText: issuedSecret.slice(0, 11) })
    .first()
  if (role === 'standalone') {
    const envRow = page.getByRole('row').filter({ hasText: 'env:readonly' })
    assert.equal(await envRow.getByRole('button', { name: '轮换' }).count(), 0)
  }
  await click('轮换', issuedRow)
  await click('生成新令牌', dlg)
  await page.locator('.secret-output').waitFor()
  await click('已保存')
  await page.locator('.secret-output').waitFor({ state: 'detached' })
  await page.getByText('宽限期', { exact: true }).first().waitFor()
  await screen('tokens-grace')
  await page.getByRole('button', { name: '撤销', exact: true }).first().click()
  await click('撤销访问令牌', dlg)
  await page.getByText('已撤销', { exact: true }).first().waitFor()
  await nav('审计日志')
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
  if (role === 'standalone') {
    await page.locator('#credential').fill(process.env.RUNBOX_TEST_FILE_READER)
    await click('Sign in')
    await nav('Workspaces')
    await page.getByRole('button', { name: 'Browse files', exact: true }).first().click()
    await click('samples')
    await click('nested')
    assert.equal(await page.getByRole('button', { name: 'Upload', exact: true }).count(), 0)
    await page.setViewportSize({ width: 390, height: 844 })
    await screen('files-mobile-dark')
    await click('example.py')
    await dlg.getByText('Read only', { exact: false }).first().waitFor()
    await page.locator('.monaco-editor').first().waitFor()
    assert.equal(await dlg.getByRole('button', { name: 'Save file' }).count(), 0)
    await page.setViewportSize({ width: 390, height: 844 })
    await screen('editor-mobile-dark')
    await click('Toggle file tree', dlg)
    await click('readme.txt', dlg)
    await page.locator('.monaco-editor .view-lines').first().waitFor()
    assert.equal(await dlg.evaluate((el) => el.scrollWidth > el.clientWidth + 1), false)
    await click('Close', dlg)
    console.log('Read-only text preview without save controls passed')
  }
  if (role === 'controller') {
    await page.locator('#credential').fill(process.env.RUNBOX_TEST_TENANT)
    await click('Sign in')
    await nav('Overview')
    await page.getByText('Live', { exact: true }).waitFor()
    await page.getByText('Workspaces', { exact: true }).first().waitFor()
    assert.equal(await page.getByRole('link', { name: 'Nodes', exact: true }).count(), 0)
    await nav('Workspaces')
    assert.equal(await page.getByRole('button', { name: 'Browse files' }).count(), 0)
    assert.equal(await page.getByRole('button', { name: 'Default policy' }).count(), 0)
    await chooseOption(page.getByRole('combobox', { name: 'Namespace' }), 'acme')
    await click('Namespace policy')
    await dlg.locator('#policy-max_upload_bytes').waitFor()
    assert.ok(await dlg.locator('#policy-max_upload_bytes').isDisabled())
    assert.equal(await dlg.getByRole('button', { name: 'Save policy' }).count(), 0)
    await click('Close', dlg)
    await nav('Tasks')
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
