import type { components } from './api/schema'
import type { Quest, QuestStatus } from './types'

// リクエスト／レスポンスの型は api/openapi.yaml から生成した型を使う
// （src/api/schema.d.ts）。fetch ラッパー自体（世代ヘッダーの保持、
// 401 リダイレクト、名声ヘッダーの解釈、ConflictError）は手書き。
type ApiError = components['schemas']['Error']
type Fame = components['schemas']['Fame']
type GameDate = components['schemas']['GameDate']

export class ConflictError extends Error {
  constructor() {
    super('データが更新されています')
    this.name = 'ConflictError'
  }
}

export async function fetchQuests(signal?: AbortSignal): Promise<Quest[]> {
  const res = await fetch('/api/quests', { signal })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (!res.ok) {
    throw new Error(`クエストの取得に失敗しました (HTTP ${res.status})`)
  }
  return (await res.json()) as Quest[]
}

export type QuestPatch = components['schemas']['QuestPatch']

// 編集フィールド。指定したものだけが書き換わる。deadline は空文字で
// クリア、delivery は null で納品を削除する。base は編集開始時点の値
// （変更するフィールド分）で、サーバー側で現在値と照合され、同じ
// フィールドが先に更新されていたら 409 になる（2タブ同時編集の
// 後勝ち上書き防止）
export type QuestEdit = components['schemas']['QuestEdit']

// 認証はGoogleログインのセッションCookie（同一オリジンなので
// fetchに自動で付く）。セッション切れで401が返ったらログインへ。
function authHeaders(): Record<string, string> {
  return { 'Content-Type': 'application/json' }
}

// 状態の世代（X-State-Generation）。全データが置き換わった
// （旧版のインポートや手動復元）あとに、置換前の画面からの
// 変更をサーバーが409で弾けるよう、応答で受け取った値を覚えて
// 変更系リクエストに付ける。409後の再取得で新しい値に更新される。
let stateGeneration: number | null = null

// ヘッダーの整数値を読む。欠落・空文字・非数値は NaN にする
// （Number('') は 0 になるため、空ヘッダーを 0 と誤読しない）
function headerInt(res: Response, name: string): number {
  const value = res.headers.get(name)
  if (value === null || value.trim() === '') return NaN
  return Number(value)
}

function noteGeneration(res: Response): void {
  const parsed = headerInt(res, 'X-State-Generation')
  if (Number.isInteger(parsed)) stateGeneration = parsed
}

function mutationHeaders(): Record<string, string> {
  const headers = authHeaders()
  if (stateGeneration !== null) {
    headers['X-State-Generation'] = String(stateGeneration)
  }
  return headers
}

// ログアウト開始後は401でログインへ遷移しない。保存待ちや
// 送信中のリクエストがCookie削除後に401を受けても、自動で
// /auth/login へ行って即再ログインしないため（Issue #68）
let loginRedirectSuppressed = false
// 抑止中に受けた401の記録。ログアウトが失敗したら、この401に
// 対するログイン遷移を後から行って認証を復旧させる
let suppressedUnauthorized = false

export function redirectToLoginIfUnauthorized(res: Response): void {
  if (res.status !== 401) return
  if (loginRedirectSuppressed) {
    suppressedUnauthorized = true
    return
  }
  window.location.href = '/auth/login'
}

// クエスト変更の結果。名声合計はサーバーが状態遷移から自動で
// 加減算し、応答ヘッダー（X-Fame-Total / X-Fame-Delta）で返す。
// fameSeq は名声スナップショットの順序で、応答が逆順に届いても
// 古い合計で画面を巻き戻さないために使う。fameTotal が null
// なのは旧版サーバー（ヘッダー無し）の応答で、その場合は画面の
// 名声表示をそのままにする。
export interface QuestMutationResult {
  quest: Quest
  fameTotal: number | null
  fameDelta: number
  fameSeq: number | null
}

// 名声合計のスナップショット（取得・手動保存の結果）
export interface FameSnapshot {
  total: number
  seq: number | null
}

function fameFromHeaders(res: Response): {
  fameTotal: number | null
  fameDelta: number
  fameSeq: number | null
} {
  const parsedTotal = headerInt(res, 'X-Fame-Total')
  const parsedDelta = headerInt(res, 'X-Fame-Delta')
  const parsedSeq = headerInt(res, 'X-Fame-Seq')
  return {
    // 安全整数を超える値は Number への変換で丸められるため、
    // 正確に読めない合計は「不明」として画面へ反映しない
    fameTotal: Number.isSafeInteger(parsedTotal) ? parsedTotal : null,
    fameDelta: Number.isSafeInteger(parsedDelta) ? parsedDelta : 0,
    fameSeq: Number.isSafeInteger(parsedSeq) ? parsedSeq : null,
  }
}

async function patchQuest(
  id: string,
  patch: QuestPatch,
): Promise<QuestMutationResult> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: mutationHeaders(),
    body: JSON.stringify(patch),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res
      .json()
      .catch(() => null)) as Partial<ApiError> | null
    throw new Error(
      data?.error ?? `クエストの更新に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

// idempotencyKey は、結果不明の作成を再送しても重複しないよう同じ
// 送信内容に同じキーを付けるためのもの（サーバーがキーから id を
// 導出する）。API 上は points / route も省略可能だが、渡し忘れを
// 型で検出できるようフロント側では必須にする
export type NewQuest = Omit<
  components['schemas']['QuestCreate'],
  'points' | 'route'
> & { points: number; route: string }

// クエストを新規作成する。id と status（未受注）はサーバーが付ける。
export async function createQuest(input: NewQuest): Promise<Quest> {
  const res = await fetch('/api/quests', {
    method: 'POST',
    headers: mutationHeaders(),
    body: JSON.stringify(input),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    // サーバーのエラーメッセージ（バリデーション理由）をそのまま出す
    const data = (await res
      .json()
      .catch(() => null)) as Partial<ApiError> | null
    throw new Error(
      data?.error ?? `クエストの作成に失敗しました (HTTP ${res.status})`,
    )
  }
  return (await res.json()) as Quest
}

// クエストの内容（名前・ポイント・ルート・期日・メモ・納品）を
// 編集する。納品を編集しても集めた個数は保持される（新しい
// 必要数でクランプ）。PUTなのは、旧版が未知フィールドを無視して
// 一部だけ適用するのを避けるため（旧版にPUTルートはなく405）。
export async function editQuest(
  id: string,
  edit: QuestEdit,
): Promise<QuestMutationResult> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'PUT',
    headers: mutationHeaders(),
    body: JSON.stringify(edit),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res
      .json()
      .catch(() => null)) as Partial<ApiError> | null
    throw new Error(
      data?.error ?? `クエストの編集に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

// クエストを削除する。既に無いidは404でエラーになる。完了済み
// クエストの削除では名声が減算されるため、結果に名声の変化が入る。
export async function deleteQuest(id: string): Promise<QuestMutationResult> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: mutationHeaders(),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res
      .json()
      .catch(() => null)) as Partial<ApiError> | null
    throw new Error(
      data?.error ?? `クエストの削除に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

export function updateQuestStatus(
  id: string,
  status: QuestStatus,
): Promise<QuestMutationResult> {
  return patchQuest(id, { status })
}

export function updateQuestCollected(
  id: string,
  collected: number,
): Promise<QuestMutationResult> {
  return patchQuest(id, { collected })
}

// 納品個数を現在値からの差分で動かす。複数タブ・連打でも
// サーバー側の現在値に加算されるため、更新が上書きで消えない。
// item は表示していた納品物で、別タブで品目が変わっていたら
// 409になる（旧品目への操作が新品目に適用されない）。
export async function updateQuestCollectedDelta(
  id: string,
  delta: number,
  item: string,
): Promise<QuestMutationResult> {
  const res = await fetch(
    `/api/quests/${encodeURIComponent(id)}/collected-delta`,
    {
      method: 'POST',
      headers: mutationHeaders(),
      body: JSON.stringify({ delta, item }),
    },
  )
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res
      .json()
      .catch(() => null)) as Partial<ApiError> | null
    throw new Error(
      data?.error ?? `クエストの更新に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

export async function fetchFameTotal(): Promise<FameSnapshot> {
  const res = await fetch('/api/fame')
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (!res.ok) {
    throw new Error(`名声合計の取得に失敗しました (HTTP ${res.status})`)
  }
  const data = (await res.json()) as Fame
  if (!Number.isSafeInteger(data.total)) {
    throw new Error('名声合計の取得に失敗しました（値が範囲外です）')
  }
  return { total: data.total, seq: fameFromHeaders(res).fameSeq }
}

export async function updateFameTotal(total: number): Promise<FameSnapshot> {
  const res = await fetch('/api/fame', {
    method: 'PUT',
    headers: mutationHeaders(),
    body: JSON.stringify({ total }),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`名声合計の保存に失敗しました (HTTP ${res.status})`)
  }
  const data = (await res.json()) as Fame
  if (!Number.isSafeInteger(data.total)) {
    throw new Error('名声合計の保存に失敗しました（値が範囲外です）')
  }
  return { total: data.total, seq: fameFromHeaders(res).fameSeq }
}

export async function fetchCurrentDate(): Promise<string> {
  const res = await fetch('/api/date')
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (!res.ok) {
    throw new Error(`ゲーム内日付の取得に失敗しました (HTTP ${res.status})`)
  }
  const data = (await res.json()) as GameDate
  return data.date
}

export async function updateCurrentDate(date: string): Promise<void> {
  const res = await fetch('/api/date', {
    method: 'PUT',
    headers: mutationHeaders(),
    body: JSON.stringify({ date }),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`ゲーム内日付の保存に失敗しました (HTTP ${res.status})`)
  }
}

// エクスポートは素のリンク遷移にしない。セッション切れ時に
// ミドルウェアの401 JSONが生表示されてしまうため、他のAPIと
// 同じくfetchで受け、401ならログインへ遷移する。成功時は
// Blobをダウンロードさせる。戻り値はダウンロードを開始したら
// true、401でログインへ遷移したら false。
export async function downloadExport(): Promise<boolean> {
  const res = await fetch('/api/export')
  if (res.status === 401) {
    redirectToLoginIfUnauthorized(res)
    return false
  }
  // 世代（X-State-Generation）はここでは更新しない。画面の
  // データは古いままなので、更新すると古い画面からの変更が
  // 本来409になるはずの世代を名乗って通ってしまう
  if (!res.ok) {
    const data = (await res
      .json()
      .catch(() => null)) as Partial<ApiError> | null
    throw new Error(
      data?.error ?? `エクスポートに失敗しました (HTTP ${res.status})`,
    )
  }
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = exportFilename(res.headers.get('Content-Disposition'))
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  // クリック直後の破棄でダウンロードが取り消されるブラウザが
  // あるため、少し遅らせて解放する
  setTimeout(() => URL.revokeObjectURL(url), 0)
  return true
}

// Content-Disposition からダウンロード名を取り出す。読めない
// 場合はサーバーの既定名にフォールバックする。パス区切り等は
// ファイル名として使えないため取り除く。
export function exportFilename(contentDisposition: string | null): string {
  const fallback = 'fame-quest-tracker.json'
  if (!contentDisposition) return fallback
  const encoded = /filename\*=UTF-8''([^;]+)/i.exec(contentDisposition)
  const plain = /filename="?([^";]+)"?/i.exec(contentDisposition)
  let name: string | null = null
  if (encoded) {
    try {
      name = decodeURIComponent(encoded[1])
    } catch {
      name = null
    }
  }
  name ??= plain?.[1] ?? null
  if (!name) return fallback
  const sanitized = name.replace(/[\\/]/g, '').trim()
  return sanitized === '' ? fallback : sanitized
}

// ログアウト。サーバーは204を返しリダイレクトしない（302だと
// fetchがログイン〜Google認可まで追跡して即再ログインする）。
// ログアウト後の表示は呼び出し側で制御する。
export async function logout(): Promise<void> {
  // 送信中の他リクエストがCookie削除後に401を受けても自動で
  // ログインへ遷移しないよう、先に抑止する。失敗したら戻す
  loginRedirectSuppressed = true
  suppressedUnauthorized = false
  try {
    const res = await fetch('/auth/logout', { method: 'POST' })
    if (!res.ok) {
      throw new Error(`ログアウトに失敗しました (HTTP ${res.status})`)
    }
    suppressedUnauthorized = false
  } catch (e) {
    loginRedirectSuppressed = false
    if (suppressedUnauthorized) {
      suppressedUnauthorized = false
      window.location.href = '/auth/login'
    }
    throw e
  }
}
