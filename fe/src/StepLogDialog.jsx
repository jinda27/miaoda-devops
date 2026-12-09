import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { api } from './api.js'
import { executionDuration, recordedDuration } from './timing.js'

const levels = { info: '信息', warning: '警告', error: '异常' }

export function stepException(job, step) {
  const failure = job.failure
  // 旧任务只保存任务级异常时，归属当前失败步骤。
  const matches = failure?.step === step.key || failure?.step === step.label
    || (!failure?.step && step.status === 'failed')
  return {
    summary: step.detail || (matches ? failure?.summary : '') || (step.status === 'failed' ? job.message : ''),
    details: matches ? (failure?.details || []).filter(Boolean) : [],
  }
}

export default function StepLogDialog({ job, step, onClose }) {
  const dialog = useRef(null)
  const [detail, setDetail] = useState(job)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [copyResult, setCopyResult] = useState('')
  const currentStep = detail.steps.find(({ key }) => key === step.key) || step
  const exception = stepException(detail, currentStep)
  const logs = currentStep.logs || []
  const duration = recordedDuration(currentStep, executionDuration(currentStep))
  const logText = logs.map((entry) => (
    `${entry.time} [${levels[entry.level] || entry.level}] ${entry.message}`
  )).join('\n')
  const report = [
    `应用：${detail.name}`, `任务：${detail.id}`, `步骤：${currentStep.label}`,
    `耗时：${duration}`, exception.summary, ...exception.details, logText,
  ].filter(Boolean).join('\n')

  useEffect(() => {
    const element = dialog.current
    const previousFocus = document.activeElement
    element.showModal()
    return () => {
      element.close()
      // 关闭后恢复到触发按钮，方便键盘继续操作。
      if (previousFocus?.isConnected) previousFocus.focus()
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    // 打开弹窗时读取完整日志，避免增加进度轮询负担。
    api('jobs/' + job.id, { params: { profile: job.profile }, signal: controller.signal })
      .then((value) => {
        if (!controller.signal.aborted) setDetail(value)
      })
      .catch((err) => {
        if (!controller.signal.aborted) setError('日志读取失败：' + err.message)
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false)
      })
    return () => controller.abort()
  }, [job.id, job.profile])

  async function copyLogs() {
    try {
      await navigator.clipboard.writeText(report)
      setCopyResult('日志已复制')
    } catch {
      setCopyResult('复制失败，请选中日志后手动复制。')
    }
  }

  return createPortal(
    <dialog ref={dialog} className="step-log-dialog" aria-labelledby="step-log-title"
      onCancel={(event) => { event.preventDefault(); onClose() }}
      onClick={(event) => {
        // 只在点击弹窗外部时关闭，保留内容区的选择操作。
        const bounds = dialog.current.getBoundingClientRect()
        if (event.target === dialog.current && (event.clientX < bounds.left || event.clientX > bounds.right
          || event.clientY < bounds.top || event.clientY > bounds.bottom)) onClose()
      }}>
      <div className="panel-header">
        <div><h2 id="step-log-title">异常日志详情</h2><p className="muted">{currentStep.label}</p></div>
        <button type="button" className="icon-button" onClick={onClose} aria-label="关闭异常日志">×</button>
      </div>
      <div className="step-log-body">
        <div className="step-log-meta">
          <span>应用：{detail.name}</span>
          <span>耗时：{duration}</span>
          <span>任务：{detail.id}</span>
        </div>
        {exception.summary && <p className={'notice ' + (currentStep.status === 'warning' ? 'info' : 'danger')}>{exception.summary}</p>}
        {exception.details.length > 0 && <pre className="step-exception-detail">{exception.details.join('\n')}</pre>}
        {error && <p className="notice danger" role="alert">{error}</p>}
        {loading ? <p className="muted" role="status">正在读取日志…</p> : (
          logs.length > 0 ? (
            <>
              {currentStep.logsTruncated && <p className="muted step-log-note">仅显示最近 120 条日志，更早的记录请查看服务日志。</p>}
              <ol className="step-log-list">
                {logs.map((entry, index) => (
                  <li key={index} className={entry.level}>
                    <div className="step-log-entry-meta">
                      <time dateTime={entry.time}>{new Date(entry.time).toLocaleString('zh-CN', { hour12: false })}</time>
                      <span>{levels[entry.level] || entry.level}</span>
                    </div>
                    <pre>{entry.message}</pre>
                  </li>
                ))}
              </ol>
            </>
          ) : <p className="muted step-log-note">该历史任务未记录步骤日志，已显示现有异常信息。</p>
        )}
      </div>
      <div className="step-log-footer">
        <span className="muted" role="status">{copyResult}</span>
        <button type="button" className="button secondary" onClick={copyLogs} disabled={loading}>复制日志</button>
        <button type="button" className="button primary" onClick={onClose}>关闭</button>
      </div>
    </dialog>, document.body,
  )
}
