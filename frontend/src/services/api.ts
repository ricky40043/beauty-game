import type { Question, GameMode } from '@/types'

/** 上傳照片到房間，回傳 photoId；接著由 WebSocket 送 SUBMIT_PHOTO */
export async function uploadPhoto(roomId: string, blob: Blob): Promise<string> {
  const form = new FormData()
  form.append('photo', blob, 'shot.jpg')

  const res = await fetch(`/api/rooms/${roomId}/photos`, { method: 'POST', body: form })
  if (!res.ok) {
    const detail = await res.json().catch(() => ({ error: '上傳失敗' }))
    throw new Error(detail.error || '上傳失敗')
  }

  const data = await res.json()
  return data.photoId as string
}

/** 取得題庫，給建房頁的題目選擇器 */
export async function fetchQuestionBank(mode: GameMode): Promise<Question[]> {
  const res = await fetch(`/api/questions?mode=${mode}`)
  if (!res.ok) throw new Error('載入題庫失敗')

  const data = await res.json()
  return data.questions as Question[]
}

/** 查房間是否存在，加入頁用來提前提示錯誤房號 */
export async function fetchRoom(roomId: string) {
  const res = await fetch(`/api/rooms/${roomId}`)
  if (!res.ok) return null
  return res.json()
}

// ── 題目示範圖後台 ────────────────────────────────────────

export interface AdminQuestion extends Question {
  hasBuiltin: boolean
  hasCustom: boolean
  imageUrl: string
  disabled: boolean
}

export interface QuestionDraft {
  text: string
  mode: GameMode
  category: string
  difficulty: number
  credit: string
}

const ADMIN_TOKEN_KEY = 'beauty_admin_token'

export const getAdminToken = () => localStorage.getItem(ADMIN_TOKEN_KEY) ?? ''
export const setAdminToken = (token: string) => localStorage.setItem(ADMIN_TOKEN_KEY, token)

function adminHeaders(): HeadersInit {
  const token = getAdminToken()
  return token ? { 'X-Admin-Token': token } : {}
}

async function unwrap(res: Response) {
  if (res.status === 401) throw new Error('後台密碼不正確')
  if (!res.ok) {
    const detail = await res.json().catch(() => ({ error: '操作失敗' }))
    throw new Error(detail.error || '操作失敗')
  }
  return res.json()
}

/** 列出所有題目與示範圖狀態 */
export async function fetchAdminExamples(): Promise<{
  questions: AdminQuestion[]
  storage: string
  protected: boolean
}> {
  return unwrap(await fetch('/api/admin/examples', { headers: adminHeaders() }))
}

/** 上傳一張示範圖蓋掉內建的 */
export async function uploadExample(questionId: number, file: File) {
  const form = new FormData()
  form.append('image', file)

  return unwrap(
    await fetch(`/api/admin/questions/${questionId}/example`, {
      method: 'POST',
      headers: adminHeaders(),
      body: form,
    }),
  )
}

/** 移除自訂圖，還原成內建示範圖 */
export async function deleteExample(questionId: number) {
  return unwrap(
    await fetch(`/api/admin/questions/${questionId}/example`, {
      method: 'DELETE',
      headers: adminHeaders(),
    }),
  )
}

/** 新增一題自訂題目 */
export async function createQuestion(draft: QuestionDraft): Promise<{ question: Question }> {
  return unwrap(
    await fetch('/api/admin/questions', {
      method: 'POST',
      headers: { ...adminHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify(draft),
    }),
  )
}

/** 修改自訂題目 */
export async function updateQuestion(
  id: number,
  draft: Omit<QuestionDraft, 'mode'>,
): Promise<{ question: Question }> {
  return unwrap(
    await fetch(`/api/admin/questions/${id}`, {
      method: 'PUT',
      headers: { ...adminHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify(draft),
    }),
  )
}

/** 刪除自訂題目（內建題不能刪，只能停用） */
export async function deleteQuestion(id: number) {
  return unwrap(
    await fetch(`/api/admin/questions/${id}`, { method: 'DELETE', headers: adminHeaders() }),
  )
}

/** 停用或重新啟用一題 */
export async function setQuestionDisabled(id: number, disabled: boolean) {
  return unwrap(
    await fetch(`/api/admin/questions/${id}/disabled`, {
      method: 'POST',
      headers: { ...adminHeaders(), 'Content-Type': 'application/json' },
      body: JSON.stringify({ disabled }),
    }),
  )
}

// ── 題目包（題目 + 圖片的 zip）──────────────────────────────

export interface PackImportResult {
  added: number
  updated: number
  images: number
  skipped: number
  warnings: string[]
}

/** 匯入題目包：題庫裡沒有的新增，已經有的（同模式、同文字）更新並換圖 */
export async function importPack(file: File): Promise<PackImportResult> {
  const form = new FormData()
  form.append('pack', file)

  return unwrap(await fetch('/api/admin/pack', { method: 'POST', headers: adminHeaders(), body: form }))
}

/** 下載題目包，回傳檔案內容與伺服器建議的檔名。mode 不給就是全部自訂題 */
export async function exportPack(mode?: GameMode): Promise<{ blob: Blob; filename: string }> {
  const res = await fetch(`/api/admin/pack${mode ? `?mode=${mode}` : ''}`, { headers: adminHeaders() })
  if (res.status === 401) throw new Error('後台密碼不正確')
  if (!res.ok) {
    const detail = await res.json().catch(() => ({ error: '匯出失敗' }))
    throw new Error(detail.error || '匯出失敗')
  }

  const encoded = /filename\*=UTF-8''([^;]+)/.exec(res.headers.get('Content-Disposition') ?? '')?.[1]
  return { blob: await res.blob(), filename: encoded ? decodeURIComponent(encoded) : 'pack.zip' }
}
