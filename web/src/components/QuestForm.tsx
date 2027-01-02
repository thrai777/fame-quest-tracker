import { useEffect, useId, useRef, useState } from 'react'
import {
  ConflictError,
  createQuest,
  editQuest,
  type QuestMutationResult,
} from '../api'
import { parseGameDate } from '../date'
import type { Quest } from '../types'
import { GameDateInput } from './GameDateInput'

interface QuestFormProps {
  // initial があれば編集モード（既存クエストの値で初期化し、
  // 保存でPUTする）。無ければ追加モード
  initial?: Quest
  onCreate?: (quest: Quest) => void
  onEdited?: (result: QuestMutationResult) => void
  onCancel?: () => void
  onConflict: () => void
  // 再取得中など、操作を止めるべきとき
  disabled?: boolean
  // 編集保存の開始・終了を親に知らせ、同じクエストの個数・
  // 状態変更と直列化する
  onEditSubmittingChange?: (id: string, submitting: boolean) => void
  // ルート・納品物の入力候補（既存クエストの登録値）。datalistで
  // サジェストするだけで、自由入力も従来どおり可能
  routeSuggestions?: string[]
  deliveryItemSuggestions?: string[]
}

// クエスト追加・編集フォーム。名前だけ必須で、納品はチェックした
// ときだけ品目と必要数を送る。追加モードでは作成できたら入力を
// 空に戻し、編集モードでは期日・メモ等の空欄も「クリア」として
// 送る（納品チェックを外すと納品自体を削除する）。
export function QuestForm({
  initial,
  onCreate,
  onEdited,
  onCancel,
  onConflict,
  disabled = false,
  onEditSubmittingChange,
  routeSuggestions = [],
  deliveryItemSuggestions = [],
}: QuestFormProps) {
  // 追加フォームと編集フォームが同時に表示されてもdatalistの
  // idが衝突しないよう、インスタンスごとに一意にする
  const formId = useId().replace(/[^a-zA-Z0-9]/g, '')
  const routeListId = `route-suggestions-${formId}`
  const deliveryItemListId = `delivery-item-suggestions-${formId}`
  const editing = initial !== undefined
  const [name, setName] = useState(initial?.name ?? '')
  const [points, setPoints] = useState(initial ? String(initial.points) : '')
  const [route, setRoute] = useState(initial?.route ?? '')
  const [deadline, setDeadline] = useState(initial?.deadline ?? '')
  const [note, setNote] = useState(initial?.note ?? '')
  const [withDelivery, setWithDelivery] = useState(
    initial?.delivery !== undefined,
  )
  const [deliveryItem, setDeliveryItem] = useState(
    initial?.delivery?.item ?? '',
  )
  const [deliveryRequired, setDeliveryRequired] = useState(
    initial?.delivery ? String(initial.delivery.required) : '',
  )
  const [submitting, setSubmitting] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  // 結果不明のまま失敗した送信を、同じ内容で再送するときに
  // 同じ冪等キーを使うための控え。内容が変われば新しいキーにする
  const pendingKeyRef = useRef<{ key: string; payload: string } | null>(null)
  // 成功時のリセット判定で「送信中に納品欄が編集されたか」を
  // 見るため、最新の入力を控えておく
  const latestDeliveryRef = useRef({
    withDelivery,
    deliveryItem,
    deliveryRequired,
  })
  useEffect(() => {
    latestDeliveryRef.current = { withDelivery, deliveryItem, deliveryRequired }
  })

  const deadlineInvalid = deadline !== '' && parseGameDate(deadline) === null
  const canSubmit =
    name.trim() !== '' &&
    !deadlineInvalid &&
    (!withDelivery ||
      (deliveryItem.trim() !== '' && Number(deliveryRequired) >= 1)) &&
    !submitting &&
    !disabled

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!canSubmit) return
    // 成功時のリセットで送信中の編集を消さないよう、送信開始
    // 時点の入力を控えておく
    const submitted = {
      name,
      points,
      route,
      deadline,
      note,
      withDelivery,
      deliveryItem,
      deliveryRequired,
    }
    setSubmitting(true)
    setFormError(null)
    if (editing) onEditSubmittingChange?.(initial.id, true)
    try {
      if (editing) {
        // 変更したフィールドだけを、編集開始時点の値（base）と
        // 一緒に送る。未変更フィールドを送ると、別タブの更新を
        // 古い値で上書きしてしまう。base照合で同じフィールドの
        // 同時編集は409になる。空欄はクリアとして送る。
        const edit: Parameters<typeof editQuest>[1] = { base: {} }
        const base = edit.base as NonNullable<typeof edit.base>
        if (name.trim() !== initial.name) {
          edit.name = name.trim()
          base.name = initial.name
        }
        const pointsValue = Number(points) || 0
        if (pointsValue !== initial.points) {
          edit.points = pointsValue
          base.points = initial.points
        }
        if (route.trim() !== initial.route) {
          edit.route = route.trim()
          base.route = initial.route
        }
        if (deadline !== (initial.deadline ?? '')) {
          edit.deadline = deadline
          base.deadline = initial.deadline ?? ''
        }
        if (note.trim() !== (initial.note ?? '')) {
          edit.note = note.trim()
          base.note = initial.note ?? ''
        }
        const delivery = withDelivery
          ? { item: deliveryItem.trim(), required: Number(deliveryRequired) }
          : null
        const initialDelivery = initial.delivery
          ? { item: initial.delivery.item, required: initial.delivery.required }
          : null
        if (JSON.stringify(delivery) !== JSON.stringify(initialDelivery)) {
          edit.delivery = delivery
          base.delivery = initialDelivery
        }
        if (Object.keys(edit).length === 1) {
          // 変更なし: 保存せずフォームを閉じる
          onCancel?.()
          return
        }
        const result = await editQuest(initial.id, edit)
        onEdited?.(result)
        return
      }
      const payload = {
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
      }
      // 同じ内容の再送では同じ冪等キーを使い、サーバー側で
      // 重複作成にならないようにする
      const payloadJson = JSON.stringify(payload)
      if (pendingKeyRef.current?.payload !== payloadJson) {
        pendingKeyRef.current = {
          key: crypto.randomUUID(),
          payload: payloadJson,
        }
      }
      const created = await createQuest({
        ...payload,
        idempotencyKey: pendingKeyRef.current.key,
      })
      pendingKeyRef.current = null
      onCreate?.(created)
      // 送信開始時から変わっていない欄だけ空に戻す（送信中に
      // 入力した次のクエストの内容は残す）
      setName((v) => (v === submitted.name ? '' : v))
      setPoints((v) => (v === submitted.points ? '' : v))
      setRoute((v) => (v === submitted.route ? '' : v))
      setDeadline((v) => (v === submitted.deadline ? '' : v))
      setNote((v) => (v === submitted.note ? '' : v))
      // 納品物・必要数が送信中に編集されていたら、トグルを
      // 切って編集欄を隠さない
      const latest = latestDeliveryRef.current
      const deliveryUnchanged =
        latest.withDelivery === submitted.withDelivery &&
        latest.deliveryItem === submitted.deliveryItem &&
        latest.deliveryRequired === submitted.deliveryRequired
      setWithDelivery((v) =>
        deliveryUnchanged && v === submitted.withDelivery ? false : v,
      )
      setDeliveryItem((v) => (v === submitted.deliveryItem ? '' : v))
      setDeliveryRequired((v) => (v === submitted.deliveryRequired ? '' : v))
    } catch (err: unknown) {
      if (err instanceof ConflictError) {
        onConflict()
        setFormError('データが更新されていたため再読み込みしました')
      } else {
        setFormError(
          err instanceof Error
            ? err.message
            : editing
              ? 'クエストの編集に失敗しました'
              : 'クエストの作成に失敗しました',
        )
      }
    } finally {
      setSubmitting(false)
      if (editing) onEditSubmittingChange?.(initial.id, false)
    }
  }

  return (
    <form
      className={editing ? 'quest-form quest-edit-form' : 'quest-form'}
      onSubmit={(e) => void handleSubmit(e)}
    >
      <h2>{editing ? 'クエストを編集' : 'クエストを追加'}</h2>
      <fieldset className="quest-form-fieldset" disabled={disabled}>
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
              list={routeListId}
              onChange={(e) => setRoute(e.target.value)}
            />
            <datalist id={routeListId}>
              {routeSuggestions.map((suggestion) => (
                <option key={suggestion} value={suggestion} />
              ))}
            </datalist>
          </label>
          <GameDateInput
            label="期日"
            value={deadline}
            invalid={deadlineInvalid}
            monthPlaceholder="9"
            dayPlaceholder="1"
            onChange={setDeadline}
          />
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
                  list={deliveryItemListId}
                  onChange={(e) => setDeliveryItem(e.target.value)}
                />
                <datalist id={deliveryItemListId}>
                  {deliveryItemSuggestions.map((suggestion) => (
                    <option key={suggestion} value={suggestion} />
                  ))}
                </datalist>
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
          <p className="date-hint">
            期日は月（1〜12）と日（1〜30）を両方入力してください
          </p>
        )}
        {formError && <p className="error">{formError}</p>}
        <div className="quest-form-actions">
          <button type="submit" className="data-button" disabled={!canSubmit}>
            {submitting
              ? editing
                ? '保存中…'
                : '追加中…'
              : editing
                ? '保存'
                : '追加'}
          </button>
          {editing && (
            <button
              type="button"
              className="data-button"
              disabled={submitting}
              onClick={onCancel}
            >
              キャンセル
            </button>
          )}
        </div>
      </fieldset>
    </form>
  )
}
