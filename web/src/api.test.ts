import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  downloadExport,
  exportFilename,
  fetchFameTotal,
  logout,
  updateFameTotal,
  updateQuestStatus,
} from './api'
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

  // 世代（X-State-Generation）はモジュール状態に保持されるため、
  // 空文字・欠落ヘッダーで上書きされないことを独立した
  // モジュールで検証する（空文字を Number('') === 0 と誤読する
  // 回帰の防止）
  it.each([
    ['空文字', { 'X-State-Generation': '' }],
    ['欠落', {}],
  ])(
    '世代ヘッダーが%sでも取得済みの世代を保持して次の更新に送る',
    async (_label, generationHeaders) => {
      vi.resetModules()
      const api = await import('./api')
      const responses = [
        new Response(JSON.stringify({ total: 4870 }), {
          headers: {
            'Content-Type': 'application/json',
            'X-State-Generation': '7',
          },
        }),
        new Response(JSON.stringify({ total: 4870 }), {
          headers: {
            'Content-Type': 'application/json',
            ...generationHeaders,
          },
        }),
        new Response(JSON.stringify({ total: 5000 }), {
          headers: { 'Content-Type': 'application/json' },
        }),
      ]
      const fetchMock = vi.fn(async () => responses.shift() as Response)
      vi.stubGlobal('fetch', fetchMock)

      await api.fetchFameTotal()
      await api.fetchFameTotal()
      await api.updateFameTotal(5000)

      expect(fetchMock).toHaveBeenLastCalledWith(
        '/api/fame',
        expect.objectContaining({
          method: 'PUT',
          headers: expect.objectContaining({ 'X-State-Generation': '7' }),
        }),
      )
    },
  )
})

describe('エクスポート（fetch化）', () => {
  it('401ならダウンロードせずログインへ遷移する', async () => {
    const location = { href: '' }
    vi.stubGlobal('window', { location })
    stubFetch({ error: '認証が必要です' }, {}, 401)
    await expect(downloadExport()).resolves.toBe(false)
    expect(location.href).toBe('/auth/login')
  })

  it('成功時はBlobをContent-Dispositionの名前でダウンロードする', async () => {
    const anchor = {
      href: '',
      download: '',
      click: vi.fn(),
      remove: vi.fn(),
    }
    const appendChild = vi.fn()
    vi.stubGlobal('document', {
      createElement: vi.fn(() => anchor),
      body: { appendChild },
    })
    const createObjectURL = vi.fn(() => 'blob:export')
    const revokeObjectURL = vi.fn()
    vi.stubGlobal('URL', { createObjectURL, revokeObjectURL })
    vi.useFakeTimers()
    try {
      stubFetch(
        { fameTotal: 4870 },
        {
          'Content-Disposition':
            'attachment; filename="fame-quest-tracker.json"',
        },
      )
      await expect(downloadExport()).resolves.toBe(true)
      expect(anchor.href).toBe('blob:export')
      expect(anchor.download).toBe('fame-quest-tracker.json')
      expect(appendChild).toHaveBeenCalledWith(anchor)
      expect(anchor.click).toHaveBeenCalledOnce()
      expect(anchor.remove).toHaveBeenCalledOnce()
      vi.runAllTimers()
      expect(revokeObjectURL).toHaveBeenCalledWith('blob:export')
    } finally {
      vi.useRealTimers()
    }
  })

  it('401以外の失敗はサーバーのエラーメッセージで例外になる', async () => {
    stubFetch({ error: 'エクスポートに失敗しました' }, {}, 500)
    await expect(downloadExport()).rejects.toThrow('エクスポートに失敗しました')
  })

  it('ファイル名を取り出し、読めなければ既定名にする', () => {
    expect(exportFilename('attachment; filename="a.json"')).toBe('a.json')
    expect(exportFilename("attachment; filename*=UTF-8''b%20c.json")).toBe(
      'b c.json',
    )
    expect(exportFilename('attachment; filename="../evil.json"')).toBe(
      '..evil.json',
    )
    expect(exportFilename(null)).toBe('fame-quest-tracker.json')
    expect(exportFilename('attachment')).toBe('fame-quest-tracker.json')
  })
})

describe('ログアウト', () => {
  it('POSTして204なら成功し、自分では遷移しない', async () => {
    const location = { href: '' }
    vi.stubGlobal('window', { location })
    const fetchMock = vi.fn(async () =>
      Promise.resolve(new Response(null, { status: 204 })),
    )
    vi.stubGlobal('fetch', fetchMock)
    await expect(logout()).resolves.toBeUndefined()
    expect(fetchMock).toHaveBeenCalledWith('/auth/logout', {
      method: 'POST',
    })
    expect(location.href).toBe('')
  })

  it('失敗応答は例外になる', async () => {
    stubFetch({ error: '不正なリクエストです' }, {}, 403)
    await expect(logout()).rejects.toThrow('ログアウトに失敗しました')
  })
})

describe('エクスポートと世代・ログアウト後の401', () => {
  function stubDownloadDom() {
    const anchor = { href: '', download: '', click: vi.fn(), remove: vi.fn() }
    vi.stubGlobal('document', {
      createElement: vi.fn(() => anchor),
      body: { appendChild: vi.fn() },
    })
    vi.stubGlobal('URL', {
      createObjectURL: vi.fn(() => 'blob:export'),
      revokeObjectURL: vi.fn(),
    })
  }

  // エクスポートで世代を更新すると、古い画面からの変更が
  // 本来409になるはずの世代を名乗って通ってしまう
  it('エクスポートは画面用の世代番号を更新しない', async () => {
    vi.resetModules()
    const api = await import('./api')
    stubDownloadDom()
    const responses = [
      new Response(JSON.stringify({ total: 4870 }), {
        headers: {
          'Content-Type': 'application/json',
          'X-State-Generation': '7',
        },
      }),
      new Response(JSON.stringify({ generation: 8 }), {
        headers: {
          'Content-Type': 'application/json',
          'X-State-Generation': '8',
        },
      }),
      new Response(JSON.stringify({ total: 5000 }), {
        headers: { 'Content-Type': 'application/json' },
      }),
    ]
    const fetchMock = vi.fn(async () => responses.shift() as Response)
    vi.stubGlobal('fetch', fetchMock)

    await api.fetchFameTotal()
    await api.downloadExport()
    await api.updateFameTotal(5000)

    expect(fetchMock).toHaveBeenLastCalledWith(
      '/api/fame',
      expect.objectContaining({
        method: 'PUT',
        headers: expect.objectContaining({ 'X-State-Generation': '7' }),
      }),
    )
  })

  it('ログアウト成功後は遅れて届く401でログインへ遷移しない', async () => {
    vi.resetModules()
    const api = await import('./api')
    const location = { href: '' }
    vi.stubGlobal('window', { location })
    const responses = [
      new Response(null, { status: 204 }),
      new Response(JSON.stringify({ error: '認証が必要です' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      }),
    ]
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => responses.shift() as Response),
    )

    await api.logout()
    await expect(api.fetchFameTotal()).rejects.toThrow()
    expect(location.href).toBe('')
  })

  it('ログアウト失敗後は401でログインへ遷移する（抑止を戻す）', async () => {
    vi.resetModules()
    const api = await import('./api')
    const location = { href: '' }
    vi.stubGlobal('window', { location })
    const responses = [
      new Response(JSON.stringify({ error: '不正なリクエストです' }), {
        status: 403,
        headers: { 'Content-Type': 'application/json' },
      }),
      new Response(JSON.stringify({ error: '認証が必要です' }), {
        status: 401,
        headers: { 'Content-Type': 'application/json' },
      }),
    ]
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => responses.shift() as Response),
    )

    await expect(api.logout()).rejects.toThrow('ログアウトに失敗しました')
    await expect(api.fetchFameTotal()).rejects.toThrow()
    expect(location.href).toBe('/auth/login')
  })
})

describe('ログアウト中の401と失敗時の復旧', () => {
  it('抑止中に401を受けてログアウトが失敗したらログインへ遷移する', async () => {
    vi.resetModules()
    const api = await import('./api')
    const location = { href: '' }
    vi.stubGlobal('window', { location })
    let resolveLogout: (res: Response) => void = () => {}
    const logoutResponse = new Promise<Response>((resolve) => {
      resolveLogout = resolve
    })
    vi.stubGlobal(
      'fetch',
      vi.fn(async (path: string) => {
        if (path === '/auth/logout') return logoutResponse
        return new Response(JSON.stringify({ error: '認証が必要です' }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        })
      }),
    )

    const logoutPromise = api.logout()
    // ログアウト応答待ちの間に他リクエストが401を受ける
    await expect(api.fetchFameTotal()).rejects.toThrow()
    expect(location.href).toBe('')

    resolveLogout(
      new Response(JSON.stringify({ error: '失敗' }), {
        status: 503,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    await expect(logoutPromise).rejects.toThrow('ログアウトに失敗しました')
    expect(location.href).toBe('/auth/login')
  })

  it('抑止中に401を受けてもログアウト成功なら遷移しない', async () => {
    vi.resetModules()
    const api = await import('./api')
    const location = { href: '' }
    vi.stubGlobal('window', { location })
    let resolveLogout: (res: Response) => void = () => {}
    const logoutResponse = new Promise<Response>((resolve) => {
      resolveLogout = resolve
    })
    vi.stubGlobal(
      'fetch',
      vi.fn(async (path: string) => {
        if (path === '/auth/logout') return logoutResponse
        return new Response(JSON.stringify({ error: '認証が必要です' }), {
          status: 401,
          headers: { 'Content-Type': 'application/json' },
        })
      }),
    )

    const logoutPromise = api.logout()
    await expect(api.fetchFameTotal()).rejects.toThrow()
    resolveLogout(new Response(null, { status: 204 }))
    await expect(logoutPromise).resolves.toBeUndefined()
    expect(location.href).toBe('')
  })
})
