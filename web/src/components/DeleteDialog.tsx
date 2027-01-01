import { useEffect, useRef } from 'react'
import type { Quest } from '../types'

interface DeleteDialogProps {
  quest: Quest
  deleting: boolean
  onCancel: () => void
  onConfirm: () => void
  // 閉じたときにフォーカスを戻す要素（削除ボタン）。削除で
  // 消えていたら戻さない
  returnFocusTo: HTMLElement | null
}

// ネイティブ dialog の showModal で、フォーカス移動・Tabの
// 閉じ込め・Escキャンセルをブラウザに任せる。開いたら
// キャンセルボタンへフォーカスし、閉じたら呼び出し元へ戻す。
export function DeleteDialog({
  quest,
  deleting,
  onCancel,
  onConfirm,
  returnFocusTo,
}: DeleteDialogProps) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const cancelRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog) return
    if (!dialog.open) dialog.showModal()
    cancelRef.current?.focus()
    return () => {
      if (dialog.open) dialog.close()
      if (returnFocusTo?.isConnected) returnFocusTo.focus()
    }
    // マウント時に一度だけ開く
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  return (
    <dialog
      ref={dialogRef}
      className="dialog"
      role="alertdialog"
      aria-modal="true"
      aria-label="クエストの削除確認"
      onCancel={(e) => {
        e.preventDefault()
        if (!deleting) onCancel()
      }}
    >
      <p>
        「{quest.name}」を削除しますか？
        <br />
        この操作は取り消せません。
        {quest.status === 'completed' && (
          <>
            <br />
            完了済みのため、名声が最大で {quest.points} pt 減ります（最低0pt）。
          </>
        )}
      </p>
      <div className="dialog-actions">
        <button
          ref={cancelRef}
          type="button"
          className="data-button"
          disabled={deleting}
          onClick={onCancel}
        >
          キャンセル
        </button>
        <button
          type="button"
          className="data-button danger-button"
          disabled={deleting}
          onClick={onConfirm}
        >
          {deleting ? '削除中…' : '削除する'}
        </button>
      </div>
    </dialog>
  )
}
