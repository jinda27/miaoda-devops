import assert from 'node:assert/strict'
import test from 'node:test'
import { api } from './api.js'

test('an old backend rejecting DELETE tells the user to restart', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => new Response('Method Not Allowed', { status: 405 }))
  await assert.rejects(api('profiles/tenant', { method: 'DELETE' }), (error) => {
    assert.equal(error.status, 405)
    assert.match(error.message, /重启平台/)
    return true
  })
})

test('a missing API returning plain text gives a restart hint', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => new Response('404 page not found', { status: 404 }))
  await assert.rejects(api('tenants/task'), (error) => {
    assert.equal(error.status, 404)
    assert.match(error.message, /重启平台/)
    return true
  })
})

test('an existing API preserves the specific failure from the backend', async (t) => {
  const message = '账号配置不存在，请刷新账号列表'
  t.mock.method(globalThis, 'fetch', async () => new Response(JSON.stringify({ message }), { status: 404 }))
  await assert.rejects(api('profiles/tenant', { method: 'DELETE' }), (error) => {
    assert.equal(error.status, 404)
    assert.equal(error.message, message)
    return true
  })
})

test('repackage sends a protected write request for the selected profile', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(url, '/api/jobs/job-id/repackage?profile=tenant')
    assert.equal(options.method, 'POST')
    assert.equal(options.headers['X-Platform-Request'], '1')
    return new Response(JSON.stringify({ id: 'new-job' }), { status: 202 })
  })
  const result = await api('jobs/job-id/repackage', { params: { profile: 'tenant' }, data: {} })
  assert.equal(result.id, 'new-job')
})

test('shutdown uses a protected POST and preserves a busy-service rejection', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    assert.equal(url, '/api/shutdown')
    assert.equal(options.method, 'POST')
    assert.equal(options.headers['X-Platform-Request'], '1')
    return new Response(JSON.stringify({ message: '有部署任务正在执行' }), { status: 409 })
  })
  await assert.rejects(api('shutdown', { data: {} }), (error) => {
    assert.equal(error.status, 409)
    assert.equal(error.message, '有部署任务正在执行')
    return true
  })
})
