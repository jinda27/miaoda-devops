export function apiURL(path, params = {}) {
  const query = new URLSearchParams(params).toString()
  return '/api/' + path + (query ? '?' + query : '')
}

export async function api(path, { params, data, signal, method = data === undefined ? 'GET' : 'POST' } = {}) {
  const form = data instanceof FormData
  const options = {
    signal,
    method,
    headers: {
      ...(method === 'GET' ? {} : { 'X-Platform-Request': '1' }),
      ...(data === undefined || form ? {} : { 'Content-Type': 'application/json' }),
    },
    ...(data === undefined ? {} : { body: form ? data : JSON.stringify(data) }),
  }
  const response = await fetch(apiURL(path, params), options)
  const result = await response.json().catch(() => ({}))
  // 保留状态码，让后台重启后的配置请求可以重新发起。
  if (!response.ok) {
    // 旧后端缺少新接口时明确提示重启，避免只显示通用错误。
    const fallback = [404, 405].includes(response.status)
      ? '本地服务接口未更新，请重启平台后重试。'
      : '请求失败，请检查本地服务后重试。'
    const error = new Error(result.message || fallback)
    error.status = response.status
    throw error
  }
  return result
}
