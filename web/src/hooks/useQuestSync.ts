import { useEffect, useRef, useState } from 'react'
import {
  ConflictError,
  deleteQuest,
  fetchCurrentDate,
  fetchFameTotal,
  fetchQuests,
  updateCurrentDate,
  updateFameTotal,
  updateQuestCollectedDelta,
  updateQuestStatus,
  type QuestMutationResult,
} from '../api'
import { parseGameDate } from '../date'
import type { Quest, QuestStatus } from '../types'

// サーバーとの同期状態を一手に引き受けるhook。クエスト一覧・
// 名声合計・現在日付の取得と保存、保存チェーンによる直列化、
// epoch/seqによる古い応答の破棄、競合（409）後の再取得と、
// 再取得中に成功した変更の合流までをここに閉じ込め、画面
// （App）は表示と入力イベントの配線だけを持つ。
//
// editingId / deleteTarget / deleteTrigger は見た目上の状態
// だが、競合時の再取得や削除完了でリセットする必要がある
// ため、同期処理と同じ場所で保持する。
export function useQuestSync() {
  const [quests, setQuests] = useState<Quest[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatingIds, setUpdatingIds] = useState<Set<string>>(() => new Set())
  const [updateError, setUpdateError] = useState<string | null>(null)
  const [fameTotal, setFameTotal] = useState(4870)
  const [fameLoaded, setFameLoaded] = useState(false)
  const [fameDirty, setFameDirty] = useState(false)
  const [fameUnavailable, setFameUnavailable] = useState(false)
  // 完了・取消・編集・削除で名声が自動で動いたときの表示
  // （例: 「名声 +130pt」）。数秒で消える。同じ文言が連続しても
  // 新しい通知として表示時間をリセットできるようidを持つ
  const [fameNotice, setFameNotice] = useState<{
    id: number
    text: string
  } | null>(null)
  const fameNoticeIdRef = useRef(0)
  // 手動入力の未送信・送信中は、自動加算の結果で入力欄を
  // 上書きしないための控え
  const fameDirtyRef = useRef(false)
  useEffect(() => {
    fameDirtyRef.current = fameDirty
  }, [fameDirty])
  useEffect(() => {
    if (fameNotice === null) return
    const timer = setTimeout(() => setFameNotice(null), 5000)
    return () => clearTimeout(timer)
  }, [fameNotice])
  // サーバーから受け取った最新の名声スナップショット。seq
  // （サーバー側の書き込み順）で古い応答を捨てる。手動保存の
  // 完了後に、保存より後で起きた自動加算へ同期するためにも使う
  const latestFameSnapshotRef = useRef<{
    total: number
    seq: number | null
  } | null>(null)
  // 手動入力の版。保存中に再入力されたら進み、古い保存の完了で
  // 新しい入力を上書き・保護解除しない
  const fameManualVersionRef = useRef(0)
  // 新しい（または同順の）スナップショットなら控えて true。
  // seqが無い旧版サーバーの応答は、順序情報を持つ控えが
  // 無いときだけ受け付ける
  const noteFameSnapshot = (total: number, seq: number | null): boolean => {
    const latest = latestFameSnapshotRef.current
    if (latest !== null) {
      if (seq === null && latest.seq !== null) return false
      if (seq !== null && latest.seq !== null && seq < latest.seq) {
        return false
      }
    }
    latestFameSnapshotRef.current = { total, seq }
    return true
  }
  const [currentDate, setCurrentDate] = useState('')
  const [dateLoaded, setDateLoaded] = useState(false)
  const [dateDirty, setDateDirty] = useState(false)
  const [dateUnavailable, setDateUnavailable] = useState(false)
  // 日付の保存失敗はクエスト操作のエラー表示と分けて保持し、
  // 次の編集か保存成功まで消さない
  const [dateSaveError, setDateSaveError] = useState<string | null>(null)
  const [dataMessage, setDataMessage] = useState<string | null>(null)
  // 編集中のクエストid（カード内に編集フォームを開く）
  const [editingId, setEditingId] = useState<string | null>(null)
  // 削除確認ダイアログの対象
  const [deleteTarget, setDeleteTarget] = useState<Quest | null>(null)
  const [deleting, setDeleting] = useState(false)
  // 競合後の再取得中は操作を止める（古い画面の対象を新しい
  // 世代で編集・削除しないため）
  const [refreshing, setRefreshing] = useState(false)
  // 削除ダイアログを閉じたときにフォーカスを戻す先
  const [deleteTrigger, setDeleteTrigger] = useState<HTMLElement | null>(null)
  // 再取得のたびに進め、初期取得の古い応答を捨てる
  const stateEpochRef = useRef(0)
  // 保存リクエストの直列化用（古い値が後から届いて上書きしない）
  const fameSaveChainRef = useRef<Promise<void>>(Promise.resolve())
  const dateSaveChainRef = useRef<Promise<void>>(Promise.resolve())
  // 競合（409）で再取得が始まったら進める。チェーンに積まれた
  // 未送信の保存は、再取得前の古い入力なので送らずに捨てる
  const fameSaveEpochRef = useRef(0)
  const dateSaveEpochRef = useRef(0)
  // 再取得の順序付け用。最後に始まった再取得だけを画面に反映する
  const refreshSeqRef = useRef(0)
  // 再取得の最中に作成が成功したら、そのクエストを再取得結果へ
  // 合流させるための控え（再取得のスナップショットが作成前でも
  // 画面から消えないように）
  const pendingCreateCollectorsRef = useRef<Set<Quest[]>>(new Set())
  // 再取得中に成功した更新・削除も同様に合流させる（古い
  // スナップショットで成功済みの変更が巻き戻らないように）
  interface MutationCollector {
    updated: Map<string, Quest>
    deleted: Set<string>
    // 再取得中に自動加算で動いた名声合計（seqが最も新しい値）
    fameTotal: number | null
    fameSeq: number | null
  }
  const pendingMutationCollectorsRef = useRef<Set<MutationCollector>>(new Set())
  const recordFame = (
    collector: MutationCollector,
    fameTotal?: number | null,
    fameSeq?: number | null,
  ) => {
    if (fameTotal == null) return
    // 応答が逆順に届いても、古い合計で新しい値を上書きしない
    if (
      collector.fameTotal !== null &&
      fameSeq != null &&
      collector.fameSeq !== null &&
      fameSeq < collector.fameSeq
    ) {
      return
    }
    collector.fameTotal = fameTotal
    collector.fameSeq = fameSeq ?? null
  }
  const recordMutation = (
    quest: Quest,
    fameTotal?: number | null,
    fameSeq?: number | null,
  ) => {
    for (const collector of pendingMutationCollectorsRef.current) {
      collector.updated.set(quest.id, quest)
      collector.deleted.delete(quest.id)
      recordFame(collector, fameTotal, fameSeq)
    }
  }
  const recordDeletion = (
    id: string,
    fameTotal?: number | null,
    fameSeq?: number | null,
  ) => {
    for (const collector of pendingMutationCollectorsRef.current) {
      collector.deleted.add(id)
      collector.updated.delete(id)
      recordFame(collector, fameTotal, fameSeq)
    }
  }
  // クエスト変更に伴う名声の自動加減算を画面へ反映する。
  // 応答が逆順に届いた古いスナップショットは捨てる。手動入力の
  // 未送信・送信中は入力欄を上書きせず、控えだけ更新する
  // （手動保存の完了時に最新値へ同期する）。
  const applyFameResult = (result: QuestMutationResult) => {
    if (result.fameTotal !== null) {
      if (!noteFameSnapshot(result.fameTotal, result.fameSeq)) return
      if (!fameDirtyRef.current) {
        setFameTotal(result.fameTotal)
      }
    }
    if (result.fameDelta !== 0) {
      const sign = result.fameDelta > 0 ? '+' : ''
      fameNoticeIdRef.current += 1
      setFameNotice({
        id: fameNoticeIdRef.current,
        text: `名声 ${sign}${result.fameDelta}pt`,
      })
    }
  }

  useEffect(() => {
    const controller = new AbortController()
    // 再取得が先に完了していたら、初期取得の古い応答で画面を
    // 巻き戻さない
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
      .then((snapshot) => {
        if (stale()) return
        // 自動更新が先に反映されていたら、遅れて届いた初期取得の
        // 古い値で巻き戻さない。手動入力中も上書きしない
        if (
          noteFameSnapshot(snapshot.total, snapshot.seq) &&
          !fameDirtyRef.current
        ) {
          setFameTotal(snapshot.total)
        }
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

  // サーバーの最新状態を取り直す（競合時の復旧用）。
  const refreshFromServer = async () => {
    stateEpochRef.current += 1
    const seq = ++refreshSeqRef.current
    const createdDuringRefresh: Quest[] = []
    pendingCreateCollectorsRef.current.add(createdDuringRefresh)
    const mutationsDuringRefresh: MutationCollector = {
      updated: new Map(),
      deleted: new Set(),
      fameTotal: null,
      fameSeq: null,
    }
    pendingMutationCollectorsRef.current.add(mutationsDuringRefresh)
    setRefreshing(true)
    try {
      const [data, fameSnapshot, date] = await Promise.all([
        fetchQuests(),
        fetchFameTotal(),
        fetchCurrentDate(),
      ])
      // 後から始まった再取得があるなら、そちらに任せて捨てる
      if (seq !== refreshSeqRef.current) return
      // 再取得中に成功した作成・更新・削除をスナップショットへ
      // 合流させる（成功済みの変更が古い取得結果で巻き戻らない）
      const merged = data
        .filter((q) => !mutationsDuringRefresh.deleted.has(q.id))
        .map((q) => mutationsDuringRefresh.updated.get(q.id) ?? q)
      const knownIds = new Set(merged.map((q) => q.id))
      setQuests([
        ...merged,
        ...createdDuringRefresh.filter(
          (q) =>
            !knownIds.has(q.id) && !mutationsDuringRefresh.deleted.has(q.id),
        ),
      ])
      setFameDirty(false)
      // 再取得中に完了等で名声が動いていたら、seqが新しい方を
      // 優先する（取得スナップショットが古い場合がある）
      const collectorFame =
        mutationsDuringRefresh.fameTotal !== null
          ? {
              total: mutationsDuringRefresh.fameTotal,
              seq: mutationsDuringRefresh.fameSeq,
            }
          : null
      const chosenFame =
        collectorFame !== null &&
        (collectorFame.seq === null ||
          fameSnapshot.seq === null ||
          collectorFame.seq >= fameSnapshot.seq)
          ? collectorFame
          : fameSnapshot
      noteFameSnapshot(chosenFame.total, chosenFame.seq)
      setFameTotal(latestFameSnapshotRef.current?.total ?? chosenFame.total)
      setFameLoaded(true)
      setFameUnavailable(false)
      setDateDirty(false)
      setCurrentDate(date)
      setDateLoaded(true)
      setDateUnavailable(false)
      // 再取得の最中に積まれた保存も、再取得前の入力なので捨てる
      fameSaveEpochRef.current += 1
      dateSaveEpochRef.current += 1
    } finally {
      pendingCreateCollectorsRef.current.delete(createdDuringRefresh)
      pendingMutationCollectorsRef.current.delete(mutationsDuringRefresh)
      if (seq === refreshSeqRef.current) setRefreshing(false)
    }
  }

  const handleConflict = () => {
    // 置換前の対象への編集・削除確認は無効化する。再取得した
    // 一覧から選び直してもらう（古いフォームの再保存で復元後の
    // データを上書きしない）
    setEditingId(null)
    setDeleteTarget(null)
    // チェーンに積まれた未送信の名声・日付保存は、競合前の
    // 古い入力。再取得した値を上書きしないよう破棄する
    fameSaveEpochRef.current += 1
    dateSaveEpochRef.current += 1
    refreshFromServer()
      .then(() =>
        setDataMessage('データが更新されていたため再読み込みしました'),
      )
      .catch(() =>
        setUpdateError('再読み込みに失敗しました。ページを更新してください'),
      )
  }

  // 名声合計は本人が編集したときだけ、少し待ってから保存する
  // （入力途中の連打対策）。読み込んだだけの値は保存しないので、
  // 別タブの新しい値を上書きしたり、公開ビルドで毎回401に
  // なったりしない。fameDirty は保存が完了するまで下ろさない:
  // 未送信・送信中の手動値を自動加算の応答で上書きしないため。
  useEffect(() => {
    if (!fameLoaded || !fameDirty) return
    const timer = setTimeout(() => {
      // 値をここで固定し、前の保存が終わってから送る（古い値が
      // 後から届いて新しい値を上書きしない）
      const total = fameTotal
      const version = fameManualVersionRef.current
      const epoch = fameSaveEpochRef.current
      fameSaveChainRef.current = fameSaveChainRef.current.then(() => {
        // 競合で再取得が始まっていたら、この古い入力は送らない
        if (fameSaveEpochRef.current !== epoch) return
        return updateFameTotal(total)
          .then((snapshot) => {
            noteFameSnapshot(snapshot.total, snapshot.seq)
            // 保存中に再入力されていたら、その入力の保護を続け、
            // 表示も同期しない（次の保存が送られる）
            if (fameManualVersionRef.current !== version) return
            setFameDirty(false)
            // 手動保存より後で起きた自動加算があれば、その合計へ
            // 同期する（保存値と表示値を一致させる）
            const latest = latestFameSnapshotRef.current
            if (latest !== null) setFameTotal(latest.total)
          })
          .catch((e: unknown) => {
            if (e instanceof ConflictError) {
              handleConflict()
            } else {
              if (fameManualVersionRef.current === version) {
                setFameDirty(false)
              }
              setUpdateError(
                e instanceof Error ? e.message : '名声合計の保存に失敗しました',
              )
            }
          })
      })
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
      const epoch = dateSaveEpochRef.current
      dateSaveChainRef.current = dateSaveChainRef.current.then(() => {
        // 競合で再取得が始まっていたら、この古い入力は送らない
        if (dateSaveEpochRef.current !== epoch) return
        return updateCurrentDate(date)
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
          })
      })
    }, 600)
    return () => clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [currentDate, dateLoaded, dateDirty])

  const applyUpdate = (quest: Quest, request: Promise<QuestMutationResult>) => {
    setUpdatingIds((prev) => new Set(prev).add(quest.id))
    setUpdateError(null)
    request
      .then((result) => {
        recordMutation(result.quest, result.fameTotal, result.fameSeq)
        applyFameResult(result)
        setQuests((prev) =>
          prev.map((q) => (q.id === result.quest.id ? result.quest : q)),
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
    if (!quest.delivery) return
    applyUpdate(
      quest,
      updateQuestCollectedDelta(quest.id, delta, quest.delivery.item),
    )
  }

  // 作成成功を一覧へ反映する。再取得の最中なら、その結果への
  // 合流用にも控える。既に一覧にあるidは二重に追加しない
  // （再取得結果に含まれていた場合や、冪等キーの再送で
  // 既存クエストが返ってきた場合）。
  const handleCreate = (quest: Quest) => {
    for (const collector of pendingCreateCollectorsRef.current) {
      collector.push(quest)
    }
    setQuests((prev) =>
      prev.some((q) => q.id === quest.id) ? prev : [...prev, quest],
    )
  }

  const handleEdited = (result: QuestMutationResult) => {
    recordMutation(result.quest, result.fameTotal, result.fameSeq)
    applyFameResult(result)
    setQuests((prev) =>
      prev.map((q) => (q.id === result.quest.id ? result.quest : q)),
    )
    // 保存待ちの間に別のクエストの編集へ移っていたら、その
    // フォームは閉じない（未保存入力を破棄しない）
    setEditingId((prev) => (prev === result.quest.id ? null : prev))
  }

  // 編集保存中は同じクエストを updating 扱いにし、個数・状態
  // 変更や削除と直列化する
  const handleEditSubmittingChange = (id: string, submitting: boolean) => {
    setUpdatingIds((prev) => {
      const next = new Set(prev)
      if (submitting) {
        next.add(id)
      } else {
        next.delete(id)
      }
      return next
    })
  }

  const handleDeleteConfirm = async () => {
    if (!deleteTarget || deleting) return
    setDeleting(true)
    setUpdateError(null)
    try {
      const result = await deleteQuest(deleteTarget.id)
      recordDeletion(deleteTarget.id, result.fameTotal, result.fameSeq)
      applyFameResult(result)
      setQuests((prev) => prev.filter((q) => q.id !== deleteTarget.id))
      if (editingId === deleteTarget.id) setEditingId(null)
      setDeleteTarget(null)
    } catch (e: unknown) {
      setDeleteTarget(null)
      if (e instanceof ConflictError) {
        handleConflict()
      } else {
        setUpdateError(
          e instanceof Error ? e.message : 'クエストの削除に失敗しました',
        )
      }
    } finally {
      setDeleting(false)
    }
  }

  // 名声の手動入力。入力のたびに版を進め、保存中の古い完了で
  // 新しい入力を上書き・保護解除しない（fameManualVersionRef）。
  const handleFameInputChange = (value: string) => {
    setFameNotice(null)
    fameManualVersionRef.current += 1
    setFameDirty(true)
    setFameTotal(Number(value) || 0)
  }

  // ログアウト成功後に同期を止める。保存待ちタイマー（600ms）は
  // dirtyを下ろすことでeffectのcleanupに破棄させ、チェーンに
  // 積まれた未送信の保存はepochを進めて送らせない。送信中の
  // リクエストがCookie削除後に401を受けてもログインへ遷移
  // しないよう、api側の抑止（logout）と合わせて使う。
  // 失敗時に呼ぶと保存待ちや初期取得を壊すため、成功後だけ呼ぶ
  const stopSync = () => {
    fameSaveEpochRef.current += 1
    dateSaveEpochRef.current += 1
    stateEpochRef.current += 1
    setFameDirty(false)
    setDateDirty(false)
  }

  // 現在日付の手動入力。保存失敗の表示は次の編集で消す。
  const handleDateInputChange = (value: string) => {
    setDateSaveError(null)
    setDateDirty(true)
    setCurrentDate(value)
  }

  return {
    quests,
    loading,
    error,
    updatingIds,
    updateError,
    fameTotal,
    fameNotice,
    fameUnavailable,
    currentDate,
    dateUnavailable,
    dateSaveError,
    dataMessage,
    editingId,
    setEditingId,
    deleteTarget,
    setDeleteTarget,
    deleting,
    refreshing,
    deleteTrigger,
    setDeleteTrigger,
    handleConflict,
    handleCreate,
    handleEdited,
    handleEditSubmittingChange,
    handleStatusChange,
    handleDeliveryChange,
    handleDeleteConfirm,
    handleFameInputChange,
    handleDateInputChange,
    stopSync,
  }
}
