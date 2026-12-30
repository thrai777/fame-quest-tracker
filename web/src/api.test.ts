import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchFameTotal, updateFameTotal, updateQuestStatus } from './api'
import type { Quest } from './types'

const quest: Quest = {
  id: 'q-1',
  name: 'テストクエスト',
  points: 130,
  route: '',
  deadline: '',
  status: 'completed',
  note: '',
}

// fetchを差し替えて、指定ヘッダー・本文の応答を返す
function stubFetch(
  body: unknown,
  headers: Record<string, string> = {},
  status = 200,
) {
  const fetchMock = vi.fn(async () =>
    Promise.resolve(
      new Response(JSON.stringify(body), {
        status,
        headers: { 'Content-Type': 'application/json', ...headers },
      }),
    ),
  )
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('クエスト変更応答の名声ヘッダー解釈', () => {
  it('X-Fame-Total / X-Fame-Delta / X-Fame-Seqを読み取る', async () => {
    stubFetch(quest, {
      'X-Fame-Total': '5000',
      'X-Fame-Delta': '130',
      'X-Fame-Seq': '42',
    })
    const result = await updateQuestStatus('q-1', 'completed')
    expect(result.quest).toEqual(quest)
    expect(result.fameTotal).toBe(5000)
    expect(result.fameDelta).toBe(130)
    expect(result.fameSeq).toBe(42)
  })

  it('減算の負数デルタも読み取る', async () => {
    stubFetch(quest, {
      'X-Fame-Total': '4870',
      'X-Fame-Delta': '-130',
      'X-Fame-Seq': '43',
    })
    const result = await updateQuestStatus('q-1', 'in_progress')
    expect(result.fameTotal).toBe(4870)
    expect(result.fameDelta).toBe(-130)
  })

  it('ヘッダーが無い旧版応答では合計・seqはnull、デルタは0', async () => {
    stubFetch(quest)
    const result = await updateQuestStatus('q-1', 'completed')
    expect(result.fameTotal).toBeNull()
    expect(result.fameDelta).toBe(0)
    expect(result.fameSeq).toBeNull()
  })

  it('不正なヘッダー値は不明として扱う', async () => {
    stubFetch(quest, {
      'X-Fame-Total': 'abc',
      'X-Fame-Delta': '1.5',
      'X-Fame-Seq': '',
    })
    const result = await updateQuestStatus('q-1', 'completed')
    expect(result.fameTotal).toBeNull()
    expect(result.fameDelta).toBe(0)
    expect(result.fameSeq).toBeNull()
  })

  it('安全整数を超える値は丸められるため反映しない', async () => {
    const tooBig = String(Number.MAX_SAFE_INTEGER + 2)
    stubFetch(quest, {
      'X-Fame-Total': tooBig,
      'X-Fame-Delta': tooBig,
      'X-Fame-Seq': tooBig,
    })
    const result = await updateQuestStatus('q-1', 'completed')
    expect(result.fameTotal).toBeNull()
    expect(result.fameDelta).toBe(0)
    expect(result.fameSeq).toBeNull()
  })

  it('安全整数の上限ちょうどは読み取る', async () => {
    stubFetch(quest, {
      'X-Fame-Total': String(Number.MAX_SAFE_INTEGER),
      'X-Fame-Delta': '0',
      'X-Fame-Seq': '1',
    })
    const result = await updateQuestStatus('q-1', 'completed')
    expect(result.fameTotal).toBe(Number.MAX_SAFE_INTEGER)
  })
})

describe('名声合計の取得・保存', () => {
  it('fetchFameTotalは本文のtotalとX-Fame-Seqを返す', async () => {
    stubFetch({ total: 4870 }, { 'X-Fame-Seq': '7' })
    await expect(fetchFameTotal()).resolves.toEqual({ total: 4870, seq: 7 })
  })

  it('fetchFameTotalはseqヘッダーが無ければseq nullを返す', async () => {
    stubFetch({ total: 0 })
    await expect(fetchFameTotal()).resolves.toEqual({ total: 0, seq: null })
  })

  it('fetchFameTotalは安全整数でないtotalをエラーにする', async () => {
    stubFetch({ total: 1.5 })
    await expect(fetchFameTotal()).rejects.toThrow('範囲外')
    stubFetch({ total: Number.MAX_SAFE_INTEGER + 1 })
    await expect(fetchFameTotal()).rejects.toThrow('範囲外')
  })

  it('updateFameTotalは保存結果とX-Fame-Seqを返す', async () => {
    const fetchMock = stubFetch({ total: 5000 }, { 'X-Fame-Seq': '8' })
    await expect(updateFameTotal(5000)).resolves.toEqual({
      total: 5000,
      seq: 8,
    })
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/fame',
      expect.objectContaining({
        method: 'PUT',
        body: JSON.stringify({ total: 5000 }),
      }),
    )
  })

  it('updateFameTotalは安全整数でない応答をエラーにする', async () => {
    stubFetch({ total: '5000' })
    await expect(updateFameTotal(5000)).rejects.toThrow('範囲外')
  })
})
