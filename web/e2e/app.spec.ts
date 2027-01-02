import { expect, test, type Page } from '@playwright/test'

// サーバーの状態を共有し、シードデータ（クエスト2件・名声4870pt・
// ゲーム内日付7/29）から始まる前提で、順番に実行する。
test.describe.serial('主要フロー', () => {
  let createdName = 'E2Eテストクエスト'

  function questCard(page: Page, name: string) {
    return page.locator('.quest-card', { hasText: name })
  }

  // 再試行時はwebServerが再起動せず、前回の試行で変更した状態が
  // 残る。各試行の開始前にAPIで状態をシード相当へ戻し、作成する
  // クエスト名も試行ごとに変えて、前回の残りと衝突しないようにする。
  test.beforeAll(async ({ request }, testInfo) => {
    createdName =
      testInfo.retry === 0
        ? 'E2Eテストクエスト'
        : `E2Eテストクエスト（再試行${testInfo.retry}）`

    interface QuestState {
      id: string
      name: string
      status: string
      delivery?: { collected: number }
    }
    const res = await request.get('/api/quests')
    expect(res.ok()).toBeTruthy()
    const quests = (await res.json()) as QuestState[]

    for (const quest of quests) {
      if (quest.name.startsWith('E2Eテストクエスト')) {
        // 前回の試行で作ったクエストは完了扱いにして、進行中の
        // 件数・獲得予定ポイントの検証に影響させない
        if (quest.status !== 'completed') {
          const patched = await request.patch(`/api/quests/${quest.id}`, {
            data: { status: 'completed' },
          })
          expect(patched.ok()).toBeTruthy()
        }
      } else if (quest.status !== 'in_progress') {
        const patched = await request.patch(`/api/quests/${quest.id}`, {
          data: { status: 'in_progress' },
        })
        expect(patched.ok()).toBeTruthy()
      }
      if (
        quest.name === 'サラミス迎賓館への野菜納入' &&
        quest.delivery &&
        quest.delivery.collected !== 16
      ) {
        const patched = await request.patch(`/api/quests/${quest.id}`, {
          data: { collected: 16 },
        })
        expect(patched.ok()).toBeTruthy()
      }
    }

    const fame = await request.put('/api/fame', { data: { total: 4870 } })
    expect(fame.ok()).toBeTruthy()
    const date = await request.put('/api/date', { data: { date: '7/29' } })
    expect(date.ok()).toBeTruthy()
  })

  test('トップページにシードデータのクエスト一覧が表示される', async ({
    page,
  }) => {
    await page.goto('/')

    await expect(
      page.getByRole('heading', { name: '名声クエスト帳' }),
    ).toBeVisible()
    await expect(questCard(page, '永遠の愛の花束')).toBeVisible()
    await expect(questCard(page, 'サラミス迎賓館への野菜納入')).toBeVisible()
    await expect(page.getByText('進行中 2 件 ・ 獲得予定 330 pt')).toBeVisible()

    // 名声4870ptはLv6で、Lv7まであと930pt
    await expect(page.getByLabel(/名声合計/)).toHaveValue('4870')
    await expect(page.getByText('名声 Lv6')).toBeVisible()
    await expect(page.getByText('Lv7まであと 930 pt')).toBeVisible()
    // Lv6帯（4800〜5800）のうち4870ptは7%
    await expect(
      page.getByRole('progressbar', { name: /名声レベル6の進捗/ }),
    ).toHaveAttribute('aria-valuenow', '7')

    // ゲーム内日付7/29から期日9/1までは32日（月・日の2欄で表示）
    await expect(page.getByLabel('ゲーム内日付の月')).toHaveValue('7')
    await expect(page.getByLabel('ゲーム内日付の日')).toHaveValue('29')
    const badge = questCard(page, '永遠の愛の花束').locator('.deadline-badge')
    await expect(badge).toHaveText('あと32日')
    await expect(badge).toHaveClass(/deadline-ok/)
  })

  test('追加フォームからクエストを作成して一覧に反映される', async ({
    page,
  }) => {
    await page.goto('/')

    await page.getByLabel('名前', { exact: true }).fill(createdName)
    await page.getByLabel('ポイント', { exact: true }).fill('150')
    // ルートは既存クエストの値（シード2件ともカイ編）が候補に出る
    const routeInput = page.getByLabel('ルート', { exact: true })
    const routeListId = await routeInput.getAttribute('list')
    expect(routeListId).toBeTruthy()
    // 再試行時は前回作成したクエストが残り候補が増えることがあるため、
    // 総数ではなく「カイ編」が重複排除されて1件だけ出ることを見る
    await expect(
      page.locator(`#${routeListId} option[value='カイ編']`),
    ).toHaveCount(1)
    await routeInput.fill('カイ編')
    // 期日は月・日の数値入力。不正な月（13月）は警告が出て追加できない
    await page.getByLabel('期日の月').fill('13')
    await page.getByLabel('期日の日').fill('5')
    await expect(
      page.getByText('期日は月（1〜12）と日（1〜30）を両方入力してください'),
    ).toBeVisible()
    await expect(
      page.getByRole('button', { name: '追加', exact: true }),
    ).toBeDisabled()
    // 月を空欄にして「-」を打つと不正入力になり、Backspaceで
    // 消すとブラウザ内部の badInput も残らない
    const deadlineMonth = page.getByLabel('期日の月')
    await deadlineMonth.fill('')
    await deadlineMonth.pressSequentially('-')
    await deadlineMonth.press('Backspace')
    await expect
      .poll(() =>
        deadlineMonth.evaluate(
          (el) =>
            (el as unknown as { validity: { badInput: boolean } }).validity
              .badInput,
        ),
      )
      .toBe(false)
    await deadlineMonth.fill('8')
    // 月「-」・日「1.5」のような表示できない組み合わせは
    // クリアボタンが出て、クリア後も badInput が残らず送信できる
    await deadlineMonth.fill('')
    await deadlineMonth.pressSequentially('-')
    await page.getByLabel('期日の日').fill('1.5')
    await expect(page.getByText('現在の値「-/1.5」')).toBeVisible()
    await page.getByRole('button', { name: '期日をクリア' }).click()
    await expect(page.getByText('現在の値「-/1.5」')).toHaveCount(0)
    for (const input of [deadlineMonth, page.getByLabel('期日の日')]) {
      await expect
        .poll(() =>
          input.evaluate(
            (el) =>
              (el as unknown as { validity: { badInput: boolean } }).validity
                .badInput,
          ),
        )
        .toBe(false)
    }
    await deadlineMonth.fill('8')
    await page.getByLabel('期日の日').fill('5')
    await page.getByLabel('メモ', { exact: true }).fill('E2Eで作成')
    await page.getByLabel('納品クエスト').check()
    // 納品物も既存値（野菜）が候補に出るが、新しい品目の自由入力もできる
    const deliveryInput = page.getByLabel('納品物', { exact: true })
    const deliveryListId = await deliveryInput.getAttribute('list')
    expect(deliveryListId).toBeTruthy()
    await expect(
      page.locator(`#${deliveryListId} option[value='野菜']`),
    ).toHaveCount(1)
    await deliveryInput.fill('薬草')
    await page.getByLabel('必要数', { exact: true }).fill('3')
    await page.getByRole('button', { name: '追加', exact: true }).click()

    const card = questCard(page, createdName)
    await expect(card).toBeVisible()
    await expect(card).toContainText('150 pt')
    await expect(card).toContainText('期日: 8/5')
    await expect(card).toContainText('薬草 0/3')
    await expect(page.getByLabel(`${createdName}の状態`)).toHaveValue(
      'not_accepted',
    )
    // 送信後はフォームが空に戻る
    await expect(page.getByLabel('名前', { exact: true })).toHaveValue('')
  })

  test('クエストの状態を変更でき、再読み込み後も保持される', async ({
    page,
  }) => {
    await page.goto('/')

    const status = page.getByLabel(`${createdName}の状態`)
    await status.selectOption('in_progress')
    await expect(status).toHaveValue('in_progress')
    await expect(page.getByText('進行中 3 件 ・ 獲得予定 480 pt')).toBeVisible()

    await status.selectOption('completed')
    await expect(status).toHaveValue('completed')
    await expect(page.getByText('進行中 2 件 ・ 獲得予定 330 pt')).toBeVisible()

    await page.reload()
    await expect(page.getByLabel(`${createdName}の状態`)).toHaveValue(
      'completed',
    )
  })

  test('クエスト完了で名声が自動加算され、取消で戻る', async ({ page }) => {
    await page.goto('/')

    // 前のテストで150ptのクエストを完了したため、名声は
    // 4870 + 150 = 5020ptになっている
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5020')
    await expect(page.getByText('Lv7まであと 780 pt')).toBeVisible()

    // 完了を取り消すと150pt減って4870ptに戻り、変化が表示される
    const status = page.getByLabel(`${createdName}の状態`)
    await status.selectOption('in_progress')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('4870')
    await expect(page.getByText('名声 -150pt')).toBeVisible()
    await expect(page.getByText('Lv7まであと 930 pt')).toBeVisible()

    // 再び完了すると+150pt表示とともに5020ptへ戻る
    await status.selectOption('completed')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5020')
    await expect(page.getByText('名声 +150pt')).toBeVisible()

    // 再読み込み後も自動加算後の値が保持される（二重加算なし）
    await page.reload()
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5020')
    await expect(page.getByLabel(`${createdName}の状態`)).toHaveValue(
      'completed',
    )
  })

  test('別クエストの応答が逆順に届いても名声表示が戻らない', async ({
    page,
  }) => {
    await page.goto('/')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5020')

    // 最初のPATCH応答だけ遅らせ、2件目の応答を先に届ける
    let patchCount = 0
    await page.route('**/api/quests/*', async (route) => {
      if (route.request().method() !== 'PATCH') {
        await route.continue()
        return
      }
      patchCount += 1
      const response = await route.fetch()
      if (patchCount === 1) {
        await new Promise((resolve) => setTimeout(resolve, 1000))
      }
      await route.fulfill({ response })
    })

    // 花束130ptを完了（応答遅延中）→ サラミス200ptを完了
    await page.getByLabel('永遠の愛の花束の状態').selectOption('completed')
    await page
      .getByLabel('サラミス迎賓館への野菜納入の状態')
      .selectOption('completed')
    // 2件目の応答で5020+130+200=5350になる
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5350')
    // 遅れた1件目の応答（5150）が届いても表示は戻らない
    await page.waitForTimeout(1500)
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5350')

    await page.unroute('**/api/quests/*')
    // 状態を戻す（5350-130-200=5020）
    await page.getByLabel('永遠の愛の花束の状態').selectOption('in_progress')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5220')
    await page
      .getByLabel('サラミス迎賓館への野菜納入の状態')
      .selectOption('in_progress')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5020')
  })

  test('手動保存中に届いた自動加算の応答で入力が上書きされない', async ({
    page,
  }) => {
    await page.goto('/')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5020')

    // 完了PATCHの応答を遅らせる（サーバー側では適用済み）
    await page.route('**/api/quests/*', async (route) => {
      if (route.request().method() !== 'PATCH') {
        await route.continue()
        return
      }
      const response = await route.fetch()
      await new Promise((resolve) => setTimeout(resolve, 2000))
      await route.fulfill({ response })
    })

    await page.getByLabel('永遠の愛の花束の状態').selectOption('completed')
    // 応答が届く前に手動で6000へ修正して保存させる
    const saved = page.waitForResponse(
      (res) =>
        res.url().includes('/api/fame') && res.request().method() === 'PUT',
    )
    await page.getByLabel(/名声合計/).fill('6000')
    await saved
    // 遅れた完了応答（5150）が届いても、手動保存値6000のまま
    await page.waitForTimeout(2500)
    await expect(page.getByLabel(/名声合計/)).toHaveValue('6000')

    await page.unroute('**/api/quests/*')
    // 状態を戻す: 完了取消で5870、手動で5020へ
    await page.getByLabel('永遠の愛の花束の状態').selectOption('in_progress')
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5870')
    const restored = page.waitForResponse(
      (res) =>
        res.url().includes('/api/fame') && res.request().method() === 'PUT',
    )
    await page.getByLabel(/名声合計/).fill('5020')
    await restored
  })

  test('名声合計を入力するとレベル表示が変わり、保存される', async ({
    page,
  }) => {
    // 初期GETの完了前に入力すると、遅れて届いた取得値で入力が
    // 上書きされる。取得完了を待ってから編集する（名声欄の初期値も
    // 4870のため、値の確認だけでは完了を判定できない）
    const fameLoaded = page.waitForResponse(
      (res) =>
        res.url().includes('/api/fame') && res.request().method() === 'GET',
    )
    await page.goto('/')
    await fameLoaded

    const saved = page.waitForResponse(
      (res) =>
        res.url().includes('/api/fame') && res.request().method() === 'PUT',
    )
    await page.getByLabel(/名声合計/).fill('5800')
    await saved

    await expect(page.getByText('名声 Lv7')).toBeVisible()
    await expect(page.getByText('Lv8まであと 1000 pt').first()).toBeVisible()

    await page.reload()
    await expect(page.getByLabel(/名声合計/)).toHaveValue('5800')
    await expect(page.getByText('名声 Lv7')).toBeVisible()
  })

  test('納品カウンタを増減できる', async ({ page }) => {
    await page.goto('/')

    const card = questCard(page, 'サラミス迎賓館への野菜納入')
    await expect(card).toContainText('野菜 16/30')

    await page
      .getByRole('button', {
        name: 'サラミス迎賓館への野菜納入：野菜を1つ増やす',
      })
      .click()
    await expect(card).toContainText('野菜 17/30')
    await expect(
      page.getByRole('progressbar', {
        name: 'サラミス迎賓館への野菜納入：野菜の納品進捗 17/30',
      }),
    ).toHaveAttribute('aria-valuenow', '57')

    await page
      .getByRole('button', {
        name: 'サラミス迎賓館への野菜納入：野菜を1つ減らす',
      })
      .click()
    await expect(card).toContainText('野菜 16/30')

    // 追加したクエストの納品カウンタも動く
    const created = questCard(page, createdName)
    await page
      .getByRole('button', { name: `${createdName}：薬草を1つ増やす` })
      .click()
    await expect(created).toContainText('薬草 1/3')
  })

  test('ゲーム内日付を変えると期日アラートの色分けが変わる', async ({
    page,
  }) => {
    // 初期GETの完了前に入力すると取得値で上書きされるため待つ
    const dateLoaded = page.waitForResponse(
      (res) =>
        res.url().includes('/api/date') && res.request().method() === 'GET',
    )
    await page.goto('/')
    await dateLoaded

    const badge = questCard(page, '永遠の愛の花束').locator('.deadline-badge')
    const monthInput = page.getByLabel('ゲーム内日付の月')
    const dayInput = page.getByLabel('ゲーム内日付の日')

    const setDate = async (date: string) => {
      const [month, day] = date.split('/')
      // 月・日の入力間隔がデバウンス（600ms）を超えると中間値も
      // 保存されるため、最終的な送信値の応答を待つ
      const saved = page.waitForResponse(
        (res) =>
          res.url().includes('/api/date') &&
          res.request().method() === 'PUT' &&
          (res.request().postDataJSON() as { date?: string }).date === date,
      )
      await monthInput.fill(month)
      await dayInput.fill(day)
      const res = await saved
      expect(res.ok()).toBeTruthy()
      expect(res.request().postDataJSON()).toEqual({ date })
    }

    // 日付保存（PUT /api/date）の送信内容を記録する
    const datePuts: unknown[] = []
    page.on('request', (req) => {
      if (req.url().includes('/api/date') && req.method() === 'PUT') {
        datePuts.push(req.postDataJSON())
      }
    })

    // 不正な月（13月）は警告が出て、デバウンス（600ms）を過ぎても
    // 保存されない（入力中は期日バッジも出ない）
    await monthInput.fill('13')
    await expect(
      page.getByText('月（1〜12）と日（1〜30）を両方入力してください'),
    ).toBeVisible()
    await expect(badge).toHaveCount(0)
    await page.waitForTimeout(900)
    expect(datePuts).toEqual([])
    await monthInput.fill('7')
    await expect(badge).toHaveText('あと32日')

    // 片方だけ空欄でも保存されず、両方空欄にすると空文字で保存される
    await expect.poll(() => datePuts).toEqual([{ date: '7/29' }])
    datePuts.length = 0
    await monthInput.fill('')
    await page.waitForTimeout(900)
    expect(datePuts).toEqual([])
    const cleared = page.waitForResponse(
      (res) =>
        res.url().includes('/api/date') &&
        res.request().method() === 'PUT' &&
        (res.request().postDataJSON() as { date?: string }).date === '',
    )
    await dayInput.fill('')
    const clearedRes = await cleared
    expect(clearedRes.ok()).toBeTruthy()
    expect(clearedRes.request().postDataJSON()).toEqual({ date: '' })
    await expect(badge).toHaveCount(0)
    // 元の日付に戻す
    await setDate('7/29')
    await expect(badge).toHaveText('あと32日')

    // 数値として未完成の入力（「-」）は空欄と区別され、
    // 空欄クリアとして保存されない。月を空欄にしてから「-」を
    // 打ち、続けて日も空欄にする経路で確認する
    datePuts.length = 0
    await monthInput.fill('')
    await monthInput.pressSequentially('-')
    await dayInput.fill('')
    await expect(
      page.getByText('月（1〜12）と日（1〜30）を両方入力してください'),
    ).toBeVisible()
    await page.waitForTimeout(900)
    expect(datePuts).toEqual([])
    // 空欄に見える月の欄でBackspaceを押すと不正入力が消え、
    // 両欄空欄として空文字が保存される
    const badInputCleared = page.waitForResponse(
      (res) =>
        res.url().includes('/api/date') &&
        res.request().method() === 'PUT' &&
        (res.request().postDataJSON() as { date?: string }).date === '',
    )
    await monthInput.click()
    await monthInput.press('Backspace')
    // ブラウザ内部の badInput も消えている（残ると送信が止まる）
    await expect
      .poll(() =>
        monthInput.evaluate(
          (el) =>
            (el as unknown as { validity: { badInput: boolean } }).validity
              .badInput,
        ),
      )
      .toBe(false)
    const badInputClearedRes = await badInputCleared
    expect(badInputClearedRes.ok()).toBeTruthy()
    expect(badInputClearedRes.request().postDataJSON()).toEqual({ date: '' })
    await expect(
      page.getByText('月（1〜12）と日（1〜30）を両方入力してください'),
    ).toHaveCount(0)
    await setDate('7/29')
    await expect(badge).toHaveText('あと32日')

    // 期日9/1の前日は警告色
    await setDate('8/30')
    await expect(badge).toHaveText('あと1日')
    await expect(badge).toHaveClass(/deadline-warn/)

    // 期日を過ぎると期限切れ表示
    await setDate('9/2')
    await expect(badge).toHaveText('期限切れ（1日超過）')
    await expect(badge).toHaveClass(/deadline-overdue/)

    // 元の日付に戻すと通常表示
    await setDate('7/29')
    await expect(badge).toHaveText('あと32日')
    await expect(badge).toHaveClass(/deadline-ok/)
  })
  test('クエストを編集・削除できる', async ({ page }) => {
    await page.goto('/')

    // 編集フォームを開いて名前・ポイントを変更する（期日は未変更）
    const editedName = `${createdName}（編集済み）`
    await page.getByRole('button', { name: `${createdName}を編集` }).click()
    const card = questCard(page, createdName)
    await expect(
      card.getByRole('heading', { name: 'クエストを編集' }),
    ).toBeVisible()
    await card.getByLabel('名前', { exact: true }).fill(editedName)
    await card.getByLabel('ポイント', { exact: true }).fill('200')
    // 期日未変更の保存では deadline / base.deadline を送らない
    const [unchangedReq] = await Promise.all([
      page.waitForRequest(
        (req) => req.url().includes('/api/quests/') && req.method() === 'PUT',
      ),
      card.getByRole('button', { name: '保存', exact: true }).click(),
    ])
    const unchangedBody = unchangedReq.postDataJSON() as {
      deadline?: string
      base?: { deadline?: string }
    }
    expect(unchangedBody.deadline).toBeUndefined()
    expect(unchangedBody.base?.deadline).toBeUndefined()
    const renamed = questCard(page, editedName)
    await expect(renamed).toBeVisible()
    await expect(renamed).toContainText('期日: 8/5')

    // 再度編集を開いて期日をクリアする
    await page.getByRole('button', { name: `${editedName}を編集` }).click()
    const card2 = questCard(page, editedName)
    await expect(
      card2.getByRole('heading', { name: 'クエストを編集' }),
    ).toBeVisible()
    // 編集フォームでもルート・納品物の候補が出る
    // （作成したクエストの薬草も候補に加わっている）
    const editRouteListId = await card2
      .getByLabel('ルート', { exact: true })
      .getAttribute('list')
    expect(editRouteListId).toBeTruthy()
    await expect(
      page.locator(`#${editRouteListId} option[value='カイ編']`),
    ).toHaveCount(1)
    const editDeliveryListId = await card2
      .getByLabel('納品物', { exact: true })
      .getAttribute('list')
    expect(editDeliveryListId).toBeTruthy()
    await expect(
      page.locator(`#${editDeliveryListId} option[value='薬草']`),
    ).toHaveCount(1)
    await expect(
      page.locator(`#${editDeliveryListId} option[value='野菜']`),
    ).toHaveCount(1)
    // 期日は月・日両方を空にするとクリアになる
    await expect(card2.getByLabel('期日の月')).toHaveValue('8')
    await expect(card2.getByLabel('期日の日')).toHaveValue('5')
    await card2.getByLabel('期日の月').fill('')
    await card2.getByLabel('期日の日').fill('')
    // クリア時は deadline:'' と元の base.deadline を送る
    const [clearedReq] = await Promise.all([
      page.waitForRequest(
        (req) => req.url().includes('/api/quests/') && req.method() === 'PUT',
      ),
      card2.getByRole('button', { name: '保存', exact: true }).click(),
    ])
    const clearedBody = clearedReq.postDataJSON() as {
      deadline?: string
      base?: { deadline?: string }
    }
    expect(clearedBody.deadline).toBe('')
    expect(clearedBody.base?.deadline).toBe('8/5')

    const edited = questCard(page, editedName)
    await expect(edited).toBeVisible()
    await expect(edited).toContainText('200 pt')
    await expect(edited).not.toContainText('期日:')
    // 納品の進捗は編集後も保持される
    await expect(edited).toContainText('薬草 1/3')
    // 保存後は編集フォームが閉じる
    await expect(
      edited.getByRole('heading', { name: 'クエストを編集' }),
    ).toHaveCount(0)

    // 編集が永続化されている（再読み込み後も残る）
    await page.reload()
    const reloaded = questCard(page, editedName)
    await expect(reloaded).toBeVisible()
    await expect(reloaded).toContainText('200 pt')
    await expect(reloaded).not.toContainText('期日:')
    await expect(reloaded).toContainText('薬草 1/3')

    // 削除は確認ダイアログでキャンセルできる
    await page.getByRole('button', { name: `${editedName}を削除` }).click()
    const dialog = page.getByRole('alertdialog', {
      name: 'クエストの削除確認',
    })
    await expect(dialog).toContainText(editedName)
    // 完了済みのため名声減算の案内が出る（0クランプを断定しない）
    await expect(dialog).toContainText('最大で 200 pt 減ります（最低0pt）')
    // 開いたらキャンセルボタンにフォーカスが移る
    await expect(
      dialog.getByRole('button', { name: 'キャンセル' }),
    ).toBeFocused()
    await dialog.getByRole('button', { name: 'キャンセル' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(edited).toBeVisible()

    // 確認して削除すると一覧から消え、再読み込み後も消えたまま
    await page.getByRole('button', { name: `${editedName}を削除` }).click()
    await page
      .getByRole('alertdialog', { name: 'クエストの削除確認' })
      .getByRole('button', { name: '削除する' })
      .click()
    await expect(questCard(page, editedName)).toHaveCount(0)

    await page.reload()
    await expect(questCard(page, editedName)).toHaveCount(0)
    await expect(questCard(page, '永遠の愛の花束')).toBeVisible()
  })

  test('旧データの自由形式の期日は現在の値が表示されクリアできる', async ({
    page,
  }) => {
    // 期日検証が入る前の旧データ（「未定」）をAPI応答の差し替えで再現する。
    // 保存（PUT）も整合する応答を返し、クリア保存まで検証できるようにする
    let legacyQuest: Record<string, unknown> | undefined
    await page.route('**/api/quests', async (route) => {
      if (route.request().method() !== 'GET') {
        await route.continue()
        return
      }
      const response = await route.fetch()
      const quests = (await response.json()) as Record<string, unknown>[]
      for (const quest of quests) {
        if (quest.name === '永遠の愛の花束') {
          quest.deadline = '未定'
          legacyQuest = quest
        }
      }
      await route.fulfill({ response, json: quests })
    })
    await page.route('**/api/quests/*', async (route) => {
      if (route.request().method() !== 'PUT' || !legacyQuest) {
        await route.continue()
        return
      }
      const { deadline: _cleared, ...rest } = legacyQuest
      await route.fulfill({ json: rest })
    })
    await page.goto('/')

    const card = questCard(page, '永遠の愛の花束')
    await expect(card).toContainText('期日: 未定')
    await page.getByRole('button', { name: '永遠の愛の花束を編集' }).click()
    // 数値入力欄では空欄に見えるため、現在の値とクリア操作が出る。
    // クリア前は不正な期日として保存できない
    await expect(card.getByText('現在の値「未定」')).toBeVisible()
    await expect(
      card.getByRole('button', { name: '保存', exact: true }),
    ).toBeDisabled()
    await card.getByRole('button', { name: '期日をクリア' }).click()
    await expect(card.getByText('現在の値「未定」')).toHaveCount(0)
    await expect(card.getByLabel('期日の月')).toHaveValue('')
    await expect(card.getByLabel('期日の日')).toHaveValue('')
    await expect(
      card.getByRole('button', { name: '保存', exact: true }),
    ).toBeEnabled()
    // 保存すると deadline:'' と base.deadline:'未定' が送られ、
    // 成功してフォームが閉じ、期日表示も消える
    const [saveReq] = await Promise.all([
      page.waitForRequest(
        (req) => req.url().includes('/api/quests/') && req.method() === 'PUT',
      ),
      card.getByRole('button', { name: '保存', exact: true }).click(),
    ])
    const saveBody = saveReq.postDataJSON() as {
      deadline?: string
      base?: { deadline?: string }
    }
    expect(saveBody.deadline).toBe('')
    expect(saveBody.base?.deadline).toBe('未定')
    await expect(
      card.getByRole('heading', { name: 'クエストを編集' }),
    ).toHaveCount(0)
    await expect(card).not.toContainText('期日:')
    await page.unroute('**/api/quests')
    await page.unroute('**/api/quests/*')
  })
})

// 認証まわり（Issue #67 / #68）。E2E環境は認証なしのため、
// 401・ログアウト応答はルート差し替えで再現する。
test.describe('エクスポートとログアウト', () => {
  test('エクスポートでJSONファイルがダウンロードできる', async ({ page }) => {
    await page.goto('/')
    const downloadPromise = page.waitForEvent('download')
    await page.getByRole('button', { name: 'エクスポート' }).click()
    const download = await downloadPromise
    expect(download.suggestedFilename()).toBe('fame-quest-tracker.json')
  })

  test('エクスポートが401なら生JSONではなくログインへ遷移する', async ({
    page,
  }) => {
    await page.route('**/api/export', async (route) => {
      await route.fulfill({
        status: 401,
        contentType: 'application/json',
        body: JSON.stringify({ error: '認証が必要です' }),
      })
    })
    await page.goto('/')
    await page.getByRole('button', { name: 'エクスポート' }).click()
    await page.waitForURL('**/auth/login')
    expect(new URL(page.url()).pathname).toBe('/auth/login')
  })

  test('ログアウトは画面下部にあり、完了表示に留まって自動再ログインしない', async ({
    page,
  }) => {
    let logoutMethod = ''
    await page.route('**/auth/logout', async (route) => {
      logoutMethod = route.request().method()
      await route.fulfill({ status: 204 })
    })
    await page.goto('/')

    // ヘッダーではなくフッター（画面下部）にある
    const footer = page.locator('footer.app-footer')
    const logoutButton = footer.getByRole('button', { name: 'ログアウト' })
    await expect(logoutButton).toBeVisible()
    await expect(
      page.locator('header').getByRole('button', { name: 'ログアウト' }),
    ).toHaveCount(0)
    const footerBox = await footer.boundingBox()
    const listBox = await page.locator('.quest-list').boundingBox()
    expect(footerBox).not.toBeNull()
    expect(listBox).not.toBeNull()
    expect(footerBox!.y).toBeGreaterThan(listBox!.y)

    await logoutButton.click()
    expect(logoutMethod).toBe('POST')
    await expect(page.getByText('ログアウトしました')).toBeVisible()
    // 自動で /auth/login へ遷移しない（明示操作でだけログインする）
    expect(new URL(page.url()).pathname).toBe('/')
    await expect(page.getByRole('link', { name: 'ログイン' })).toHaveAttribute(
      'href',
      '/auth/login',
    )
  })

  test('保存待ちがある状態でログアウトしても自動再ログインしない', async ({
    page,
  }) => {
    await page.route('**/auth/logout', async (route) => {
      await route.fulfill({ status: 204 })
    })
    // Cookie削除後の保存が401になる状況を再現する
    let fameSaveAttempts = 0
    await page.route('**/api/fame', async (route) => {
      if (route.request().method() === 'PUT') {
        fameSaveAttempts += 1
        await route.fulfill({
          status: 401,
          contentType: 'application/json',
          body: JSON.stringify({ error: '認証が必要です' }),
        })
        return
      }
      await route.continue()
    })
    await page.goto('/')
    const fameInput = page.getByLabel(/名声合計/)
    await expect(fameInput).not.toHaveValue('')
    const currentFame = Number(await fameInput.inputValue())

    // 名声を編集して保存待ち（600ms）を作ってから即ログアウト
    await fameInput.fill(String(currentFame + 10))
    await page
      .locator('footer.app-footer')
      .getByRole('button', { name: 'ログアウト' })
      .click()
    await expect(page.getByText('ログアウトしました')).toBeVisible()

    // 保存タイマーが発火する時間を過ぎても遷移しない
    await page.waitForTimeout(1200)
    expect(new URL(page.url()).pathname).toBe('/')
    await expect(page.getByText('ログアウトしました')).toBeVisible()
    // 保存待ち自体が破棄され、401になる通信も起きていない
    expect(fameSaveAttempts).toBe(0)
  })

  test('ログアウトに失敗したら保存待ちは破棄されず保存される', async ({
    page,
  }) => {
    await page.route('**/auth/logout', async (route) => {
      await route.fulfill({
        status: 403,
        contentType: 'application/json',
        body: JSON.stringify({ error: '不正なリクエストです' }),
      })
    })
    let fameSaveAttempts = 0
    await page.route('**/api/fame', async (route) => {
      if (route.request().method() === 'PUT') fameSaveAttempts += 1
      await route.continue()
    })
    await page.goto('/')
    const fameInput = page.getByLabel(/名声合計/)
    await expect(fameInput).not.toHaveValue('')
    const currentFame = Number(await fameInput.inputValue())

    await fameInput.fill(String(currentFame + 10))
    await page
      .locator('footer.app-footer')
      .getByRole('button', { name: 'ログアウト' })
      .click()
    await expect(
      page.getByText('ログアウトに失敗しました (HTTP 403)'),
    ).toBeVisible()
    // 保存待ちが生きていて、600ms後に保存が送られる
    await expect.poll(() => fameSaveAttempts).toBe(1)
    expect(new URL(page.url()).pathname).toBe('/')
  })

  test('初期読み込み中のログアウト失敗でも読み込みが完了する', async ({
    page,
  }) => {
    await page.route('**/api/quests', async (route) => {
      await new Promise((resolve) => setTimeout(resolve, 800))
      await route.continue()
    })
    await page.route('**/auth/logout', async (route) => {
      await route.fulfill({
        status: 403,
        contentType: 'application/json',
        body: JSON.stringify({ error: '不正なリクエストです' }),
      })
    })
    await page.goto('/')
    await page
      .locator('footer.app-footer')
      .getByRole('button', { name: 'ログアウト' })
      .click()
    await expect(
      page.getByText('ログアウトに失敗しました (HTTP 403)'),
    ).toBeVisible()
    // 初期取得の応答が破棄されず、一覧が表示される
    await expect(page.locator('.quest-card').first()).toBeVisible()
  })
})
