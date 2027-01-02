import { useState } from 'react'
import './App.css'
import { downloadExport, logout } from './api'
import { DeleteDialog } from './components/DeleteDialog'
import { GameDateInput } from './components/GameDateInput'
import { QuestCard } from './components/QuestCard'
import { QuestForm } from './components/QuestForm'
import { daysUntil, parseGameDate } from './date'
import { fameProgress, pointsToLevel } from './fame'
import { useQuestSync } from './hooks/useQuestSync'
import { collectQuestSuggestions } from './suggestions'
import type { Quest } from './types'

export default function App() {
  const {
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
  } = useQuestSync()
  const [loggedOut, setLoggedOut] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [exportError, setExportError] = useState<string | null>(null)
  const [loggingOut, setLoggingOut] = useState(false)
  const [logoutError, setLogoutError] = useState<string | null>(null)

  const handleExport = async () => {
    setExporting(true)
    setExportError(null)
    try {
      await downloadExport()
    } catch (e) {
      setExportError(
        e instanceof Error ? e.message : 'エクスポートに失敗しました',
      )
    } finally {
      setExporting(false)
    }
  }

  const handleLogout = async () => {
    setLoggingOut(true)
    setLogoutError(null)
    try {
      // 送信中の保存がCookie削除後に401を受けても自動再ログイン
      // しないよう、logout()側で401遷移を抑止する。同期の停止は
      // 成功後だけ行い、失敗時に保存待ちや初期取得を壊さない
      await logout()
      stopSync()
      // 自動で /auth/login へ行くとGoogle側のセッションで即
      // 再ログインしてしまうため、完了表示に留めて明示的な
      // ログイン操作を待つ
      setLoggedOut(true)
    } catch (e) {
      setLogoutError(
        e instanceof Error ? e.message : 'ログアウトに失敗しました',
      )
    } finally {
      setLoggingOut(false)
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

  // ルート・納品物の入力候補は既存クエストの登録値から作る
  const suggestions = collectQuestSuggestions(quests)

  const fame = fameProgress(fameTotal)
  const toLevel8 = pointsToLevel(fameTotal, 8)

  if (loggedOut) {
    return (
      <div className="app logged-out">
        <h1>名声クエスト帳</h1>
        <p role="status">ログアウトしました</p>
        <a className="data-button" href="/auth/login">
          ログイン
        </a>
      </div>
    )
  }

  return (
    <div className="app">
      <header>
        <h1>名声クエスト帳</h1>
        <p className="subtitle">人助け・名声管理</p>
        <div className="fame">
          <label className="fame-input">
            名声合計
            <input
              type="number"
              min={0}
              step={10}
              value={fameTotal}
              disabled={fameUnavailable || refreshing}
              onChange={(e) => handleFameInputChange(e.target.value)}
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
          {fameNotice && (
            <span className="fame-notice" role="status">
              {fameNotice.text}
            </span>
          )}
          <div
            className="fame-progress"
            role="progressbar"
            aria-label={
              fame.level < 12
                ? `名声レベル${fame.level}の進捗 ${fame.percent}%、次のレベルまであと${fame.toNextLevel}pt`
                : '名声レベル上限到達'
            }
            aria-valuenow={fame.percent}
            aria-valuemin={0}
            aria-valuemax={100}
          >
            <div
              className="fame-progress-bar"
              style={{ width: `${fame.percent}%` }}
            />
          </div>
        </div>
        <div className="current-date">
          <span className="date-input">
            <GameDateInput
              label="ゲーム内日付"
              value={currentDate}
              disabled={dateUnavailable || refreshing}
              invalid={dateInvalid}
              monthPlaceholder="7"
              dayPlaceholder="29"
              onChange={handleDateInputChange}
            />
          </span>
          {dateInvalid && (
            <span className="date-hint">
              月（1〜12）と日（1〜30）を両方入力してください
            </span>
          )}
          {dateSaveError && <span className="date-hint">{dateSaveError}</span>}
        </div>
        <div className="data-controls">
          <button
            type="button"
            className="data-button"
            disabled={exporting}
            onClick={() => void handleExport()}
          >
            エクスポート
          </button>
          {dataMessage && <span className="data-message">{dataMessage}</span>}
          {exportError && (
            <span className="error" role="alert">
              {exportError}
            </span>
          )}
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
            onCreate={handleCreate}
            onConflict={handleConflict}
            disabled={refreshing}
            routeSuggestions={suggestions.routes}
            deliveryItemSuggestions={suggestions.deliveryItems}
          />
        )}
        {!loading && !error && (
          <p className="summary">
            進行中 {inProgress.length} 件 ・ 獲得予定 {totalPoints} pt
          </p>
        )}
        {!loading && !error && (
          <ul className="quest-list">
            {sortedQuests.map(({ quest: q, days }) => (
              <QuestCard
                key={q.id}
                quest={q}
                updating={
                  updatingIds.has(q.id) || refreshing || editingId === q.id
                }
                daysRemaining={days}
                onStatusChange={handleStatusChange}
                onDeliveryChange={handleDeliveryChange}
                onEditClick={(quest) =>
                  setEditingId((prev) => (prev === quest.id ? null : quest.id))
                }
                onDeleteClick={(quest) => {
                  setDeleteTrigger(document.activeElement as HTMLElement | null)
                  setDeleteTarget(quest)
                }}
              >
                {editingId === q.id && (
                  <QuestForm
                    initial={q}
                    onEdited={handleEdited}
                    onCancel={() =>
                      setEditingId((prev) => (prev === q.id ? null : prev))
                    }
                    onConflict={handleConflict}
                    disabled={refreshing}
                    onEditSubmittingChange={handleEditSubmittingChange}
                    routeSuggestions={suggestions.routes}
                    deliveryItemSuggestions={suggestions.deliveryItems}
                  />
                )}
              </QuestCard>
            ))}
          </ul>
        )}
      </main>
      <footer className="app-footer">
        <button
          type="button"
          className="data-button"
          disabled={loggingOut}
          onClick={() => void handleLogout()}
        >
          ログアウト
        </button>
        {logoutError && (
          <span className="error" role="alert">
            {logoutError}
          </span>
        )}
      </footer>
      {deleteTarget && (
        <DeleteDialog
          quest={deleteTarget}
          deleting={deleting}
          onCancel={() => setDeleteTarget(null)}
          onConfirm={() => void handleDeleteConfirm()}
          returnFocusTo={deleteTrigger}
        />
      )}
    </div>
  )
}
