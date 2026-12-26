import { useEffect, useRef, useState } from 'react'
import './App.css'
import {
  ConflictError,
  createQuest,
  currentGeneration,
  fetchCurrentDate,
  fetchFameTotal,
  fetchQuests,
  importState,
  updateCurrentDate,
  updateFameTotal,
  updateQuestCollectedDelta,
  updateQuestStatus,
} from './api'
import { daysUntil, deadlineLabel, deadlineLevel, parseGameDate } from './date'
import { fameProgress, pointsToLevel } from './fame'
import type { Quest, QuestStatus } from './types'

const STATUS_LABEL: Record<QuestStatus, string> = {
  not_accepted: '未受注',
  in_progress: '進行中',
  completed: '完了',
  failed: '失敗',
}

const STATUS_OPTIONS = Object.keys(STATUS_LABEL) as QuestStatus[]

interface DeliveryProgressProps {
  quest: Quest
  updating: boolean
  onDeliveryChange: (quest: Quest, delta: number) => void
}

function DeliveryProgress({
  quest,
  updating,
  onDeliveryChange,
}: DeliveryProgressProps) {
  const d = quest.delivery
  if (!d) return null
  const remaining = Math.max(d.required - d.collected, 0)
  const percent = Math.min(100, Math.round((d.collected / d.required) * 100))
  return (
    <div className="delivery">
      <div className="delivery-text">
        <span>
          {d.item} {d.collected}/{d.required}
          {remaining > 0 ? `（あと ${remaining}）` : '（納品可能）'}
        </span>
        <span className="delivery-controls">
          <button
            type="button"
            aria-label={`${quest.name}：${d.item}を1つ減らす`}
            disabled={updating || d.collected <= 0}
            onClick={() => onDeliveryChange(quest, -1)}
          >
            −
          </button>
          <button
            type="button"
            aria-label={`${quest.name}：${d.item}を1つ増やす`}
            disabled={updating || d.collected >= d.required}
            onClick={() => onDeliveryChange(quest, 1)}
          >
            ＋
          </button>
        </span>
      </div>
      <div
        className="progress"
        role="progressbar"
        aria-label={`${quest.name}：${d.item}の納品進捗 ${d.collected}/${d.required}`}
        aria-valuenow={percent}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <div className="progress-bar" style={{ width: `${percent}%` }} />
      </div>
    </div>
  )
}

interface QuestCardProps {
  quest: Quest
  updating: boolean
  // 期日までの残り日数。期日なし・完了/失敗・現在日付未設定なら null
  daysRemaining: number | null
  onStatusChange: (quest: Quest, status: QuestStatus) => void
  onDeliveryChange: (quest: Quest, delta: number) => void
}

function QuestCard({
  quest,
  updating,
  daysRemaining,
  onStatusChange,
  onDeliveryChange,
}: QuestCardProps) {
  return (
    <li className="quest-card">
      <div className="quest-head">
        <span className="quest-name">{quest.name}</span>
        <select
          className={`status status-select status-${quest.status}`}
          aria-label={`${quest.name}の状態`}
          value={quest.status}
          disabled={updating}
          onChange={(e) => onStatusChange(quest, e.target.value as QuestStatus)}
        >
          {STATUS_OPTIONS.map((s) => (
            <option key={s} value={s}>
              {STATUS_LABEL[s]}
            </option>
          ))}
        </select>
      </div>
      <div className="quest-meta">
        <span>{quest.points} pt</span>
        <span>{quest.route}</span>
        {quest.deadline && <span>期日: {quest.deadline}</span>}
        {daysRemaining !== null && (
          <span
            className={`deadline-badge deadline-${deadlineLevel(daysRemaining)}`}
          >
            {deadlineLabel(daysRemaining)}
          </span>
        )}
      </div>
      {quest.note && <div className="quest-note">{quest.note}</div>}
      <DeliveryProgress
        quest={quest}
        updating={updating}
        onDeliveryChange={onDeliveryChange}
      />
    </li>
  )
}

interface QuestFormProps {
  onCreate: (quest: Quest) => void
  onConflict: () => void
}

// クエスト追加フォーム。名前だけ必須で、納品はチェックしたときだけ
// 品目と必要数を送る。作成できたら入力を空に戻す。
function QuestForm({ onCreate, onConflict }: QuestFormProps) {
  const [name, setName] = useState('')
  const [points, setPoints] = useState('')
  const [route, setRoute] = useState('')
  const [deadline, setDeadline] = useState('')
  const [note, setNote] = useState('')
  const [withDelivery, setWithDelivery] = useState(false)
  const [deliveryItem, setDeliveryItem] = useState('')
  const [deliveryRequired, setDeliveryRequired] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  const deadlineInvalid = deadline !== '' && parseGameDate(deadline) === null
  const canSubmit =
    name.trim() !== '' &&
    !deadlineInvalid &&
    (!withDelivery ||
      (deliveryItem.trim() !== '' && Number(deliveryRequired) >= 1)) &&
    !submitting

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!canSubmit) return
    setSubmitting(true)
    setFormError(null)
    try {
      const created = await createQuest({
        name: name.trim(),
        points: Number(points) || 0,
        route: route.trim(),
        ...(deadline !== '' ? { deadline } : {}),
        ...(note.trim() !== '' ? { note: note.trim() } : {}),
        ...(withDelivery
          ? {
              delivery: {
                item: deliveryItem.trim(),
                required: Number(deliveryRequired),
              },
            }
          : {}),
      })
      onCreate(created)
      setName('')
      setPoints('')
      setDeadline('')
      setNote('')
      setWithDelivery(false)
      setDeliveryItem('')
      setDeliveryRequired('')
    } catch (err: unknown) {
      if (err instanceof ConflictError) {
        onConflict()
        setFormError('データが更新されていたため再読み込みしました')
      } else {
        setFormError(
          err instanceof Error ? err.message : 'クエストの作成に失敗しました',
        )
      }
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <form className="quest-form" onSubmit={(e) => void handleSubmit(e)}>
      <h2>クエストを追加</h2>
      <div className="quest-form-fields">
        <label>
          名前
          <input
            type="text"
            value={name}
            required
            placeholder="永遠の愛の花束"
            onChange={(e) => setName(e.target.value)}
          />
        </label>
        <label>
          ポイント
          <input
            type="number"
            min={0}
            step={10}
            value={points}
            placeholder="130"
            onChange={(e) => setPoints(e.target.value)}
          />
        </label>
        <label>
          ルート
          <input
            type="text"
            value={route}
            placeholder="カイ編"
            onChange={(e) => setRoute(e.target.value)}
          />
        </label>
        <label>
          期日
          <input
            type="text"
            inputMode="numeric"
            value={deadline}
            placeholder="9/1"
            aria-invalid={deadlineInvalid}
            onChange={(e) => setDeadline(e.target.value)}
          />
        </label>
        <label>
          メモ
          <input
            type="text"
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </label>
        <label className="quest-form-delivery-toggle">
          <input
            type="checkbox"
            checked={withDelivery}
            onChange={(e) => setWithDelivery(e.target.checked)}
          />
          納品クエスト
        </label>
        {withDelivery && (
          <>
            <label>
              納品物
              <input
                type="text"
                value={deliveryItem}
                placeholder="野菜"
                onChange={(e) => setDeliveryItem(e.target.value)}
              />
            </label>
            <label>
              必要数
              <input
                type="number"
                min={1}
                value={deliveryRequired}
                placeholder="30"
                onChange={(e) => setDeliveryRequired(e.target.value)}
              />
            </label>
          </>
        )}
      </div>
      {deadlineInvalid && (
        <p className="date-hint">期日は「月/日」の形式で入力してください</p>
      )}
      {formError && <p className="error">{formError}</p>}
      <button type="submit" className="data-button" disabled={!canSubmit}>
        {submitting ? '追加中…' : '追加'}
      </button>
    </form>
  )
}

export default function App() {
  const [quests, setQuests] = useState<Quest[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatingIds, setUpdatingIds] = useState<Set<string>>(() => new Set())
  const [updateError, setUpdateError] = useState<string | null>(null)
  const [fameTotal, setFameTotal] = useState(4870)
  const [fameLoaded, setFameLoaded] = useState(false)
  const [fameDirty, setFameDirty] = useState(false)
  const [fameUnavailable, setFameUnavailable] = useState(false)
  const [currentDate, setCurrentDate] = useState('')
  const [dateLoaded, setDateLoaded] = useState(false)
  const [dateDirty, setDateDirty] = useState(false)
  const [dateUnavailable, setDateUnavailable] = useState(false)
  // 日付の保存失敗はクエスト操作のエラー表示と分けて保持し、
  // 次の編集か保存成功まで消さない
  const [dateSaveError, setDateSaveError] = useState<string | null>(null)
  const [dataMessage, setDataMessage] = useState<string | null>(null)
  const importInputRef = useRef<HTMLInputElement>(null)
  const fameEditGenerationRef = useRef<string | null>(null)
  const dateEditGenerationRef = useRef<string | null>(null)
  // インポート・再取得のたびに進め、初期取得の古い応答を捨てる
  const stateEpochRef = useRef(0)
  // 保存リクエストの直列化用（古い値が後から届いて上書きしない）
  const fameSaveChainRef = useRef<Promise<void>>(Promise.resolve())
  const dateSaveChainRef = useRef<Promise<void>>(Promise.resolve())

  useEffect(() => {
    const controller = new AbortController()
    // インポート・再取得が先に完了していたら、初期取得の古い
    // 応答で画面を巻き戻さない
    const epoch = stateEpochRef.current
    const stale = () => stateEpochRef.current !== epoch
    fetchQuests(controller.signal)
      .then((data) => {
        if (stale()) return
        setQuests(data)
        setLoading(false)
      })
      .catch((e: unknown) => {
        if (e instanceof DOMException && e.name === 'AbortError') return
        if (stale()) return
        setError(e instanceof Error ? e.message : '不明なエラーが発生しました')
        setLoading(false)
      })
    fetchFameTotal()
      .then((total) => {
        if (stale()) return
        setFameTotal(total)
        setFameLoaded(true)
        setFameUnavailable(false)
      })
      .catch(() => {
        if (stale()) return
        // 取得できないまま編集を保存しないよう、入力を止めて知らせる
        setFameUnavailable(true)
        setUpdateError(
          '名声合計を取得できませんでした。ページを再読み込みしてください',
        )
      })
    fetchCurrentDate()
      .then((date) => {
        if (stale()) return
        setCurrentDate(date)
        setDateLoaded(true)
        setDateUnavailable(false)
      })
      .catch(() => {
        if (stale()) return
        setDateUnavailable(true)
        setUpdateError(
          'ゲーム内日付を取得できませんでした。ページを再読み込みしてください',
        )
      })
    return () => controller.abort()
  }, [])

  // サーバーの最新状態を取り直す（世代競合時の復旧用）。
  const refreshFromServer = async () => {
    stateEpochRef.current += 1
    const [data, total, date] = await Promise.all([
      fetchQuests(),
      fetchFameTotal(),
      fetchCurrentDate(),
    ])
    setQuests(data)
    setFameDirty(false)
    setFameTotal(total)
    setFameLoaded(true)
    setFameUnavailable(false)
    setDateDirty(false)
    setCurrentDate(date)
    setDateLoaded(true)
    setDateUnavailable(false)
  }

  const handleConflict = () => {
    refreshFromServer()
      .then(() =>
        setDataMessage('データが更新されていたため再読み込みしました'),
      )
      .catch(() =>
        setUpdateError('再読み込みに失敗しました。ページを更新してください'),
      )
  }

  // 名声合計は本人が編集したときだけ、少し待ってから保存する
  // （入力途中の連打対策）。読み込んだだけの値やインポート直後の
  // 値は保存しないので、別タブの新しい値を上書きしたり、公開
  // ビルドで毎回401になったりしない。
  useEffect(() => {
    if (!fameLoaded || !fameDirty) return
    const timer = setTimeout(() => {
      setFameDirty(false)
      // 値と編集時の世代をここで固定し、前の保存が終わってから
      // 送る（古い値が後から届いて新しい値を上書きしない）
      const total = fameTotal
      const generation = fameEditGenerationRef.current
      fameSaveChainRef.current = fameSaveChainRef.current.then(() =>
        updateFameTotal(total, generation).catch((e: unknown) => {
          if (e instanceof ConflictError) {
            handleConflict()
          } else {
            setUpdateError(
              e instanceof Error ? e.message : '名声合計の保存に失敗しました',
            )
          }
        }),
      )
    }, 600)
    return () => clearTimeout(timer)
    // handleConflict は安定した参照ではないが、再実行条件は
    // fameTotal / fameDirty の変化で十分
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [fameTotal, fameLoaded, fameDirty])

  // ゲーム内日付も名声合計と同じく、編集したときだけ少し待って
  // 保存する。不正な形式（入力途中など）は保存しない。
  useEffect(() => {
    if (!dateLoaded || !dateDirty) return
    if (currentDate !== '' && parseGameDate(currentDate) === null) return
    const timer = setTimeout(() => {
      setDateDirty(false)
      const date = currentDate
      const generation = dateEditGenerationRef.current
      dateSaveChainRef.current = dateSaveChainRef.current.then(() =>
        updateCurrentDate(date, generation)
          .then(() => setDateSaveError(null))
          .catch((e: unknown) => {
            if (e instanceof ConflictError) {
              handleConflict()
            } else {
              setDateSaveError(
                e instanceof Error
                  ? e.message
                  : 'ゲーム内日付の保存に失敗しました',
              )
            }
          }),
      )
    }, 600)
    return () => clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentDate, dateLoaded, dateDirty])

  const applyUpdate = (quest: Quest, request: Promise<Quest>) => {
    setUpdatingIds((prev) => new Set(prev).add(quest.id))
    setUpdateError(null)
    request
      .then((updated) => {
        setQuests((prev) =>
          prev.map((q) => (q.id === updated.id ? updated : q)),
        )
      })
      .catch((e: unknown) => {
        if (e instanceof ConflictError) {
          handleConflict()
        } else {
          setUpdateError(
            e instanceof Error ? e.message : 'クエストの更新に失敗しました',
          )
        }
      })
      .finally(() =>
        setUpdatingIds((prev) => {
          const next = new Set(prev)
          next.delete(quest.id)
          return next
        }),
      )
  }

  const handleStatusChange = (quest: Quest, status: QuestStatus) => {
    if (status === quest.status) return
    applyUpdate(quest, updateQuestStatus(quest.id, status))
  }

  const handleDeliveryChange = (quest: Quest, delta: number) => {
    applyUpdate(quest, updateQuestCollectedDelta(quest.id, delta))
  }

  const handleImportFile = async (file: File) => {
    if (
      !window.confirm(
        '現在のデータをインポート内容で置き換えます。よろしいですか？',
      )
    ) {
      return
    }
    setDataMessage(null)
    setUpdateError(null)
    try {
      await importState(await file.text())
      stateEpochRef.current += 1
      const [data, total, date] = await Promise.all([
        fetchQuests(),
        fetchFameTotal(),
        fetchCurrentDate(),
      ])
      setQuests(data)
      setFameDirty(false)
      setFameTotal(total)
      setFameLoaded(true)
      setFameUnavailable(false)
      // 未保存の編集を持ち越さない（古い世代での不要な保存と
      // 競合表示を防ぐ）
      setDateDirty(false)
      setCurrentDate(date)
      setDateLoaded(true)
      setDateUnavailable(false)
      setDateSaveError(null)
      setDataMessage('インポートしました')
    } catch (e: unknown) {
      if (e instanceof ConflictError) {
        handleConflict()
      } else {
        setUpdateError(
          e instanceof Error ? e.message : 'インポートに失敗しました',
        )
      }
    }
  }

  const inProgress = quests.filter((q) => q.status === 'in_progress')
  const totalPoints = inProgress.reduce((sum, q) => sum + q.points, 0)

  // 期日アラート: 未完了で期日のあるクエストは残り日数の少ない順に
  // 先頭へ寄せ、それ以外は元の順序のまま後ろに置く。
  const daysRemainingOf = (quest: Quest): number | null => {
    if (!quest.deadline) return null
    if (quest.status === 'completed' || quest.status === 'failed') return null
    if (currentDate === '') return null
    return daysUntil(currentDate, quest.deadline)
  }
  const sortedQuests = quests
    .map((quest, index) => ({ quest, index, days: daysRemainingOf(quest) }))
    .sort((a, b) => {
      if (a.days !== null && b.days !== null) return a.days - b.days
      if (a.days !== null) return -1
      if (b.days !== null) return 1
      return a.index - b.index
    })

  const dateInvalid = currentDate !== '' && parseGameDate(currentDate) === null

  const fame = fameProgress(fameTotal)
  const toLevel8 = pointsToLevel(fameTotal, 8)

  return (
    <div className="app">
      <header>
        <h1>fame-quest-tracker</h1>
        <p className="subtitle">
          『ファイアーエムブレム 万紫千紅』人助け・名声管理
        </p>
        {!loading && !error && (
          <p className="summary">
            進行中 {inProgress.length} 件 ・ 獲得予定 {totalPoints} pt
          </p>
        )}
        <div className="fame">
          <label className="fame-input">
            名声合計
            <input
              type="number"
              min={0}
              step={10}
              value={fameTotal}
              disabled={fameUnavailable}
              onChange={(e) => {
                fameEditGenerationRef.current = currentGeneration()
                setFameDirty(true)
                setFameTotal(Number(e.target.value) || 0)
              }}
            />
            pt
          </label>
          <span className="fame-level">名声 Lv{fame.level}</span>
          {fame.level < 12 ? (
            <span>
              Lv{fame.level + 1}まであと {fame.toNextLevel} pt
            </span>
          ) : (
            <span>上限到達</span>
          )}
          {toLevel8 > 0 && <span>Lv8まであと {toLevel8} pt</span>}
        </div>
        <div className="current-date">
          <label className="date-input">
            ゲーム内日付
            <input
              type="text"
              inputMode="numeric"
              placeholder="7/29"
              value={currentDate}
              disabled={dateUnavailable}
              aria-invalid={dateInvalid}
              onChange={(e) => {
                dateEditGenerationRef.current = currentGeneration()
                setDateSaveError(null)
                setDateDirty(true)
                setCurrentDate(e.target.value)
              }}
            />
          </label>
          {dateInvalid && (
            <span className="date-hint">「月/日」の形式で入力してください</span>
          )}
          {dateSaveError && <span className="date-hint">{dateSaveError}</span>}
        </div>
        <div className="data-controls">
          <a className="data-button" href="/api/export" download>
            エクスポート
          </a>
          <button
            type="button"
            className="data-button"
            onClick={() => {
              void fetch('/auth/logout', { method: 'POST' }).then(() => {
                window.location.href = '/auth/login'
              })
            }}
          >
            ログアウト
          </button>
          <button
            type="button"
            className="data-button"
            onClick={() => importInputRef.current?.click()}
          >
            インポート
          </button>
          <input
            ref={importInputRef}
            type="file"
            accept="application/json,.json"
            hidden
            onChange={(e) => {
              const file = e.target.files?.[0]
              e.target.value = ''
              if (file) void handleImportFile(file)
            }}
          />
          {dataMessage && <span className="data-message">{dataMessage}</span>}
        </div>
      </header>
      <main>
        {loading && <p>読み込み中…</p>}
        {error && (
          <p className="error">
            {error}
            <br />
            APIサーバー（go run ./cmd/server）が起動しているか確認してください。
          </p>
        )}
        {updateError && <p className="error">{updateError}</p>}
        {!loading && !error && (
          <QuestForm
            onCreate={(quest) => setQuests((prev) => [...prev, quest])}
            onConflict={handleConflict}
          />
        )}
        {!loading && !error && (
          <ul className="quest-list">
            {sortedQuests.map(({ quest: q, days }) => (
              <QuestCard
                key={q.id}
                quest={q}
                updating={updatingIds.has(q.id)}
                daysRemaining={days}
                onStatusChange={handleStatusChange}
                onDeliveryChange={handleDeliveryChange}
              />
            ))}
          </ul>
        )}
      </main>
    </div>
  )
}
