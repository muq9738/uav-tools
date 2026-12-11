// 智图联动展示接入程序声明的流程，以及景构从 Terra 观测到的重建状态。

const STATE_TEXT = {
  pending: '等待', running: '进行中', succeeded: '完成', failed: '失败', skipped: '跳过', fallback: '回退继续',
}
const RUN_TEXT = { running: '进行中', succeeded: '已完成', failed: '失败' }
const host = value => { try { return new URL(value).hostname } catch { return value } }

export function formatRunDuration(run, now = Date.now()) {
  if (run.createdAt === '0001-01-01T00:00:00Z') return '未知'
  const start = run.createdAt ? Date.parse(run.createdAt) : NaN
  const end = run.state === 'running' ? now : run.finishedAt ? Date.parse(run.finishedAt) : NaN
  if (!Number.isFinite(start) || !Number.isFinite(end) || end < start) return '未知'
  let seconds = Math.floor((end - start) / 1000)
  const parts = []
  for (const [size, unit] of [[86400, '天'], [3600, '小时'], [60, '分钟'], [1, '秒']]) {
    const value = Math.floor(seconds / size)
    if (value || (size === 1 && !parts.length)) parts.push(`${value}${unit}`)
    seconds %= size
  }
  return parts.join(' ')
}

export function setupTerraLink({ api }) {
  const $ = id => document.getElementById(id)
  const settingsHeaders = { 'X-Jinggou-Settings': '1' }
  let data = null
  let busy = false
  let timer = null
  let durationTimer = null
  let visible = false
  let revision = 0
  let connectionHint = '检测中'
  const durations = new Map()

  let sayTimer = null
  const say = (text, kind = '') => {
    $('terra-link-status').textContent = text
    $('terra-link-status').dataset.state = kind
    clearTimeout(sayTimer)
    if (kind === 'done') sayTimer = setTimeout(() => say(''), 8000)
  }

  async function save(patch) {
    if (busy || !data) return false
    busy = true
    revision++
    lock()
    try {
      data.settings = await api('/api/terra-link/settings', { method: 'PUT', headers: settingsHeaders, body: JSON.stringify(patch) })
      connectionHint = ''
      let message = 'webhook 已保存'
      if (patch.enabled !== undefined) message = data.settings.enabled ? '已开启 Terra 接管' : '已关闭 Terra 接管'
      say(message, 'done')
      return true
    } catch (error) {
      say(error.message, 'error')
      return false
    } finally {
      busy = false
      renderSettings()
    }
  }

  function lock() {
    const settings = data?.settings
    const canEnable = !connectionHint && settings?.connected
    $('terra-link-enabled').disabled = busy || (!canEnable && !settings?.enabled)
    for (const id of ['terra-link-save', 'terra-link-test']) $(id).disabled = busy || !data
  }

  function renderSettings() {
    lock()
    const settings = data?.settings
    const badge = $('terra-link-connection')
    const connected = !connectionHint && settings?.connected
    const status = connectionHint || (connected ? '已连接 DJI Terra' : '未连接 DJI Terra')
    if (badge.textContent !== status) badge.textContent = status
    badge.className = connected ? 'badge succeeded' : 'badge'
    badge.title = settings?.connectionError || ''
    $('terra-link-enabled').checked = !!settings?.enabled
    let mode = '连接本机 DJI Terra 后可以开启接管。'
    if (connectionHint === '检测中') mode = '正在检查本机连接…'
    else if (settings?.enabled) mode = connected ? '景构将为 codev 提交重建任务。' : '接管已暂停，连接恢复后可继续提交。'
    else if (connected) mode = '开启后，由景构向 Terra 提交重建任务。'
    $('terra-link-mode').textContent = mode
    if (!settings) return
    if (document.activeElement !== $('terra-link-webhook') && !$('terra-link-webhook').dataset.dirty) {
      $('terra-link-webhook').value = data.settings.webhookUrl || ''
    }
  }

  $('terra-link-enabled').addEventListener('change', async event => {
    const toggle = event.target
    const enabled = toggle.checked
    const hadFocus = document.activeElement === toggle
    toggle.checked = !!data?.settings.enabled
    say(enabled ? '正在开启 Terra 接管…' : '正在关闭 Terra 接管…')
    if (!await save({ enabled })) await refresh()
    if (hadFocus && visible && !toggle.disabled && document.activeElement === document.body) {
      toggle.focus({ preventScroll: true })
    }
  })
  $('terra-link-webhook').addEventListener('input', event => { event.target.dataset.dirty = '1' })
  $('terra-link-form').addEventListener('submit', async event => {
    event.preventDefault()
    const field = $('terra-link-webhook')
    const submitted = field.value
    if (await save({ webhookUrl: submitted.trim() }) && field.value === submitted) {
      delete field.dataset.dirty
    }
  })
  $('terra-link-test').addEventListener('click', async () => {
    if (busy) return
    busy = true
    lock()
    say('正在发送测试告警…')
    try {
      await api('/api/terra-link/webhook-test', { method: 'POST', headers: settingsHeaders, body: JSON.stringify({ webhookUrl: $('terra-link-webhook').value.trim() }) })
      say('测试事件已送达 webhook 接收端', 'done')
    } catch (error) {
      say('发送失败：' + error.message, 'error')
    } finally {
      busy = false
      lock()
    }
  })
  $('terra-link-search').addEventListener('input', renderRuns)

  const time = value => value ? new Date(value).toLocaleString('zh-CN', { hour12: false }) : ''
  const el = (tag, className, text) => {
    const node = document.createElement(tag)
    if (className) node.className = className
    if (text !== undefined) node.textContent = text
    return node
  }

  function nodeDetail(state) {
    const parts = []
    if (state?.message) parts.push(state.message)
    for (const [key, value] of Object.entries(state?.detail || {})) parts.push(`${key}: ${typeof value === 'object' ? JSON.stringify(value) : value}`)
    if (state?.startedAt) parts.push('开始 ' + time(state.startedAt))
    if (state?.finishedAt) parts.push('结束 ' + time(state.finishedAt))
    return parts.join('\n')
  }

  // 按阶段分列绘制节点；不属于本次素材来源的节点显示为“不适用”，任务结束后未走到的节点显示为“未执行”。
  function topology(run) {
    const wrap = el('div', 'topology')
    const phases = []
    for (const def of run.topology || data.nodes) {
      let phase = phases.find(p => p.name === def.phase)
      if (!phase) phases.push(phase = { name: def.phase, nodes: [] })
      phase.nodes.push(def)
    }
    phases.forEach((phase, index) => {
      if (index) wrap.append(el('div', 'topology-link'))
      const column = el('div', 'topology-phase')
      column.append(el('div', 'topology-phase-name', phase.name))
      for (const def of phase.nodes) {
        const state = run.nodes?.[def.key]
        const off = !state && def.only && run.source && def.only !== run.source
        const key = state?.state || (off ? 'off' : 'pending')
        const node = el('div', `topology-node ${key}`)
        node.append(el('span', 'topology-dot'))
        const text = el('div', 'topology-text')
        text.append(el('span', 'topology-label', def.label), el('span', 'topology-state', off ? '不适用' : !state && run.endedAt ? '未执行' : STATE_TEXT[key] || key))
        if (state?.message) text.append(el('span', 'topology-message', state.message))
        node.append(text)
        node.title = nodeDetail(state) || def.label
        column.append(node)
      }
      wrap.append(column)
    })
    return wrap
  }

  function updateDurations() {
    const now = Date.now()
    for (const [node, run] of durations) node.textContent = '已用 ' + formatRunDuration(run, now)
  }

  function renderRuns() {
    const list = $('terra-link-runs')
    if (!data) return
    const query = $('terra-link-search').value.trim().toLowerCase()
    const allRuns = data.runs ?? []
    const runs = allRuns.filter(run => !query || [run.taskId, run.name, run.env, run.client].some(v => (v || '').toLowerCase().includes(query))).slice(0, 50)
    $('terra-link-count').textContent = String(allRuns.length)
    durations.clear()
    list.replaceChildren(...runs.map(run => {
      const card = el('article', 'link-run')
      const head = el('header', 'link-run-head')
      const title = el('div', 'link-run-title')
      const name = el('div', 'link-run-name')
      name.append(el('strong', '', run.name || run.taskId), el('span', `badge ${run.state}`, RUN_TEXT[run.state] || run.state))
      title.append(name, el('span', 'sub', [`任务 ${run.taskId}`, run.client, host(run.env), run.sourceLabel || run.source].filter(Boolean).join(' · ')))
      const meta = el('div', 'link-run-meta')
      const duration = el('span', 'link-run-duration')
      duration.title = '从首次创建到整体结束；进行中的任务持续累计'
      if (run.state === 'running') durations.set(duration, run)
      else duration.textContent = '总耗时 ' + formatRunDuration(run)
      meta.append(duration, el('span', 'time', '更新于 ' + time(run.updatedAt)))
      head.append(title, meta)
      card.append(head, topology(run))
      if (run.endError) card.append(el('p', 'link-end-error', '执行异常结束：' + run.endError))
      if (run.alerts?.length) {
        const alerts = el('ul', 'link-alerts')
        for (const alert of run.alerts.slice(-3)) {
          const hook = { sent: '已推送 webhook', failed: 'webhook 推送失败：' + (alert.error || ''), off: '未配置 webhook' }[alert.webhook] || alert.webhook
          alerts.append(el('li', alert.webhook === 'failed' ? 'failed' : '', `${time(alert.at)} 报错：${alert.message}（${hook}）`))
        }
        card.append(alerts)
      }
      return card
    }))
    updateDurations()
    $('terra-link-empty').hidden = runs.length > 0
    $('terra-link-empty').textContent = query ? '没有匹配的任务' : '接入程序上报任务后会显示在这里'
  }

  async function refresh() {
    if (busy || !visible) return
    const request = ++revision
    try {
      const next = await api('/api/terra-link')
      if (request !== revision || !visible) return
      data = next
      if (connectionHint === '连接状态未知') say('')
      connectionHint = ''
      renderSettings()
      renderRuns()
    } catch (error) {
      if (request !== revision || !visible) return
      connectionHint = '连接状态未知'
      if (data) data.settings = { ...data.settings, connected: false, active: false, connectionError: error.message }
      renderSettings()
      say('无法读取智图联动数据：' + error.message, 'error')
    }
  }

  return {
    async show() {
      if (!visible) {
        connectionHint = '检测中'
        renderSettings()
      }
      visible = true
      await refresh()
      if (!visible) return
      clearInterval(timer)
      clearInterval(durationTimer)
      timer = setInterval(refresh, 4000)
      durationTimer = setInterval(updateDurations, 1000)
    },
    hide() {
      visible = false
      revision++
      clearInterval(timer)
      clearInterval(durationTimer)
      timer = durationTimer = null
    },
  }
}
