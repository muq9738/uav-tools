// 智图联动展示接入程序声明的流程，以及景构从 Terra 观测到的重建状态。

const STATE_TEXT = {
  pending: '等待', running: '进行中', succeeded: '完成', failed: '失败', skipped: '跳过', fallback: '回退继续',
}
const RUN_TEXT = { running: '进行中', succeeded: '已完成', failed: '失败' }
const host = value => { try { return new URL(value).hostname } catch { return value } }

export function setupTerraLink({ api }) {
  const $ = id => document.getElementById(id)
  const settingsHeaders = { 'X-Jinggou-Settings': '1' }
  let data = null
  let busy = false
  let timer = null

  let sayTimer = null
  const say = (text, kind = '') => {
    $('terra-link-status').textContent = text
    $('terra-link-status').dataset.state = kind
    clearTimeout(sayTimer)
    if (kind === 'done') sayTimer = setTimeout(() => say(''), 8000)
  }

  async function save(patch) {
    if (busy) return
    busy = true
    lock()
    try {
      const next = { ...data.settings, ...patch }
      data.settings = await api('/api/terra-link/settings', { method: 'PUT', headers: settingsHeaders, body: JSON.stringify(next) })
      say(patch.enabled === undefined ? 'webhook 已保存' : (data.settings.enabled ? '已开启 Terra 提交接口' : '已关闭 Terra 提交接口'), 'done')
    } catch (error) {
      say(error.message, 'error')
    } finally {
      busy = false
      renderSettings()
    }
  }

  function lock() {
    for (const id of ['terra-link-enabled', 'terra-link-save', 'terra-link-test']) $(id).disabled = busy || !data
  }

  function renderSettings() {
    lock()
    if (!data) return
    $('terra-link-enabled').checked = data.settings.enabled
    $('terra-link-mode').textContent = data.settings.enabled
      ? '已开启。本机程序可通过 HTTP 接口创建工程、导入照片并提交重建。'
      : '开启后，本机程序可通过景构向已登录的 DJI Terra 提交重建。'
    if (document.activeElement !== $('terra-link-webhook') && !$('terra-link-webhook').dataset.dirty) {
      $('terra-link-webhook').value = data.settings.webhookUrl || ''
    }
  }

  $('terra-link-enabled').addEventListener('change', event => {
    const enabled = event.target.checked
    event.target.checked = data.settings.enabled
    save({ enabled })
  })
  $('terra-link-webhook').addEventListener('input', event => { event.target.dataset.dirty = '1' })
  $('terra-link-form').addEventListener('submit', async event => {
    event.preventDefault()
    await save({ webhookUrl: $('terra-link-webhook').value.trim() })
    delete $('terra-link-webhook').dataset.dirty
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

  function renderRuns() {
    const list = $('terra-link-runs')
    if (!data) return
    const query = $('terra-link-search').value.trim().toLowerCase()
    const allRuns = data.runs ?? []
    const runs = allRuns.filter(run => !query || [run.taskId, run.name, run.env, run.client].some(v => (v || '').toLowerCase().includes(query))).slice(0, 50)
    $('terra-link-count').textContent = String(allRuns.length)
    list.replaceChildren(...runs.map(run => {
      const card = el('article', 'link-run')
      const head = el('header', 'link-run-head')
      const title = el('div', 'link-run-title')
      title.append(el('strong', '', run.name || run.taskId), el('span', 'sub', [`任务 ${run.taskId}`, run.client, host(run.env), run.sourceLabel || run.source].filter(Boolean).join(' · ')))
      const badge = el('span', `badge ${run.state}`, RUN_TEXT[run.state] || run.state)
      head.append(title, badge, el('span', 'time', '更新于 ' + time(run.updatedAt)))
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
    $('terra-link-empty').hidden = runs.length > 0
    $('terra-link-empty').textContent = query ? '没有匹配的任务' : data.settings.enabled ? '接入程序提交任务后会显示在这里' : '开启智图联动后可提交重建任务'
  }

  async function refresh() {
    try {
      data = await api('/api/terra-link')
      renderSettings()
      renderRuns()
    } catch (error) {
      say('无法读取智图联动数据：' + error.message, 'error')
    }
  }

  return {
    async show() {
      await refresh()
      clearInterval(timer)
      timer = setInterval(refresh, 4000)
    },
    hide() {
      clearInterval(timer)
      timer = null
    },
  }
}
