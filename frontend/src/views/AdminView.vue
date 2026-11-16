<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  createQuestion,
  deleteExample,
  deleteQuestion,
  exportPack,
  fetchAdminExamples,
  getAdminToken,
  importPack,
  setAdminToken,
  setQuestionDisabled,
  updateQuestion,
  uploadExample,
  type AdminQuestion,
  type PackImportResult,
} from '@/services/api'
import { useUIStore } from '@/stores/ui'
import { CATEGORY_LABELS, IMITATE_CATEGORIES, MODE_LABELS, SOLO_CATEGORIES } from '@/types'
import type { GameMode } from '@/types'

const router = useRouter()
const ui = useUIStore()

const questions = ref<AdminQuestion[]>([])
const storageDir = ref('')
const needsToken = ref(false)
const loading = ref(false)
const loadError = ref('')
const token = ref(getAdminToken())

const filter = ref<'imitate' | 'group' | 'solo' | 'custom' | 'missing' | 'all'>('group')
/** 「模仿題」底下再依四個分類細分，all = 不分 */
const imitateCategory = ref('all')
const busyId = ref(0)

// 上傳後檔名不變，加一個版本參數才不會被瀏覽器快取擋住看到舊圖
const version = ref(Date.now())

const load = async () => {
  loading.value = true
  loadError.value = ''
  try {
    const data = await fetchAdminExamples()
    questions.value = data.questions
    storageDir.value = data.storage
    needsToken.value = data.protected
    version.value = Date.now()
  } catch (error) {
    loadError.value = error instanceof Error ? error.message : '載入失敗'
  } finally {
    loading.value = false
  }
}

onMounted(load)

const saveToken = () => {
  setAdminToken(token.value.trim())
  load()
}

const visible = computed(() => {
  switch (filter.value) {
    case 'imitate':
      return questions.value.filter(
        (q) => q.mode === 'imitate' && (imitateCategory.value === 'all' || q.category === imitateCategory.value),
      )
    case 'group':
      return questions.value.filter((q) => q.mode === 'group')
    case 'solo':
      return questions.value.filter((q) => q.mode === 'solo')
    case 'custom':
      return questions.value.filter((q) => q.isCustom)
    case 'missing':
      return questions.value.filter((q) => !q.hasBuiltin && !q.hasCustom)
    default:
      return questions.value
  }
})

const counts = computed(() => ({
  custom: questions.value.filter((q) => q.isCustom).length,
  withImage: questions.value.filter((q) => q.hasBuiltin || q.hasCustom).length,
  disabled: questions.value.filter((q) => q.disabled).length,
}))

// ── 新增／編輯題目 ────────────────────────────────────────

const editorOpen = ref(false)
const editingId = ref(0)
const draft = reactive({
  text: '',
  mode: 'solo' as GameMode,
  category: 'custom',
  difficulty: 1,
  credit: '',
})
/** 新增題目時順便選的圖（模仿題沒有圖就不成題，所以放在同一個表單裡） */
const draftImage = ref<File | null>(null)

// 模仿模式有自己的一組分類，跟拍照題的不混用
const categoryOptions = computed(() =>
  draft.mode === 'imitate' ? IMITATE_CATEGORIES : [...SOLO_CATEGORIES, 'group', 'custom'],
)
const defaultCategory = (mode: GameMode) =>
  mode === 'imitate'
    ? imitateCategory.value !== 'all'
      ? imitateCategory.value
      : IMITATE_CATEGORIES[0]
    : mode === 'group'
      ? 'group'
      : 'custom'

watch(
  () => draft.mode,
  (mode) => {
    if (!categoryOptions.value.includes(draft.category)) draft.category = defaultCategory(mode)
  },
)

const openCreate = () => {
  editingId.value = 0
  draft.text = ''
  draft.mode = filter.value === 'group' || filter.value === 'imitate' ? filter.value : 'solo'
  draft.category = defaultCategory(draft.mode)
  draft.difficulty = 1
  draft.credit = ''
  draftImage.value = null
  editorOpen.value = true
}

const openEdit = (question: AdminQuestion) => {
  editingId.value = question.id
  draft.text = question.text
  draft.mode = question.mode
  draft.category = question.category
  draft.difficulty = question.difficulty
  draft.credit = question.credit ?? ''
  draftImage.value = null
  editorOpen.value = true
}

const pickDraftImage = (event: Event) => {
  draftImage.value = (event.target as HTMLInputElement).files?.[0] ?? null
}

const saveDraft = async () => {
  if (!draft.text.trim()) {
    ui.showError('題目內容不能是空的')
    return
  }

  try {
    if (editingId.value) {
      await updateQuestion(editingId.value, {
        text: draft.text,
        category: draft.category,
        difficulty: draft.difficulty,
        credit: draft.credit,
      })
      ui.showSuccess('題目已更新')
    } else {
      const { question } = await createQuestion({ ...draft })
      if (draftImage.value) {
        try {
          await uploadExample(question.id, draftImage.value)
        } catch (error) {
          // 題目已經建好了，只是圖沒上去：講清楚，讓房主在清單上補傳就好
          editorOpen.value = false
          await load()
          ui.showError(`題目已新增，但圖片沒有上傳成功：${error instanceof Error ? error.message : '上傳失敗'}`)
          return
        }
      }
      ui.showSuccess('題目已新增')
    }
    editorOpen.value = false
    await load()
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '儲存失敗')
  }
}

const removeQuestion = async (question: AdminQuestion) => {
  if (!window.confirm(`確定要刪除「${question.text}」嗎？這題的示範圖也會一起刪掉。`)) return

  busyId.value = question.id
  try {
    await deleteQuestion(question.id)
    ui.showSuccess('題目已刪除')
    await load()
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '刪除失敗')
  } finally {
    busyId.value = 0
  }
}

const toggleDisabled = async (question: AdminQuestion) => {
  busyId.value = question.id
  try {
    await setQuestionDisabled(question.id, !question.disabled)
    ui.showSuccess(question.disabled ? '已重新啟用' : '已停用，之後不會被抽到')
    await load()
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '操作失敗')
  } finally {
    busyId.value = 0
  }
}

// ── 示範圖 ────────────────────────────────────────────────

const pick = async (question: AdminQuestion, event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return

  busyId.value = question.id
  try {
    await uploadExample(question.id, file)
    ui.showSuccess(`第 ${question.id} 題的圖已更新`)
    await load()
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '上傳失敗')
  } finally {
    busyId.value = 0
  }
}

const revert = async (question: AdminQuestion) => {
  busyId.value = question.id
  try {
    await deleteExample(question.id)
    ui.showSuccess(question.hasBuiltin ? '已還原成內建示範圖' : '已移除自訂圖')
    await load()
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '移除失敗')
  } finally {
    busyId.value = 0
  }
}

const imageSrc = (question: AdminQuestion) =>
  question.imageUrl ? `${question.imageUrl}?v=${version.value}` : ''

// ── 看大圖 ───────────────────────────────────────────────
// 縮圖看不出圖糊不糊、主角有沒有在畫面裡，所以點一下用主畫面對照原圖時同樣的大小放大。
// 可以左右切換，一口氣把整批匯入的圖檢查完。

const previewId = ref(0)
const previewSize = ref({ width: 0, height: 0 })
const withImage = computed(() => visible.value.filter((q) => q.imageUrl))
const previewIndex = computed(() => withImage.value.findIndex((q) => q.id === previewId.value))
const previewing = computed(() => withImage.value[previewIndex.value] ?? null)

const showPreview = (id: number) => {
  previewSize.value = { width: 0, height: 0 }
  previewId.value = id
}

const stepPreview = (delta: number) => {
  const list = withImage.value
  if (previewIndex.value < 0 || list.length < 2) return
  showPreview(list[(previewIndex.value + delta + list.length) % list.length].id)
}

const onPreviewLoad = (event: Event) => {
  const img = event.target as HTMLImageElement
  previewSize.value = { width: img.naturalWidth, height: img.naturalHeight }
}

/** 長邊不到這個像素數，投到電視上通常看得出糊 */
const SMALL_IMAGE_PX = 600
const previewTooSmall = computed(() => {
  const longSide = Math.max(previewSize.value.width, previewSize.value.height)
  return longSide > 0 && longSide < SMALL_IMAGE_PX
})

const onPreviewKey = (event: KeyboardEvent) => {
  if (!previewing.value || editorOpen.value) return
  if (event.key === 'Escape') previewId.value = 0
  else if (event.key === 'ArrowLeft') stepPreview(-1)
  else if (event.key === 'ArrowRight') stepPreview(1)
}

onMounted(() => window.addEventListener('keydown', onPreviewKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onPreviewKey))

// ── 題目包：整批匯入／下載 ────────────────────────────────

const packBusy = ref(false)
const packResult = ref<PackImportResult | null>(null)

const pickPack = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return

  packBusy.value = true
  packResult.value = null
  try {
    packResult.value = await importPack(file)
    ui.showSuccess(`匯入完成：新增 ${packResult.value.added} 題、更新 ${packResult.value.updated} 題`)
    filter.value = 'imitate'
    await load()
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '匯入失敗')
  } finally {
    packBusy.value = false
  }
}

const downloadPack = async (mode?: GameMode) => {
  packBusy.value = true
  try {
    const { blob, filename } = await exportPack(mode)
    const href = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = href
    link.download = filename
    link.click()
    setTimeout(() => URL.revokeObjectURL(href), 1000)
  } catch (error) {
    ui.showError(error instanceof Error ? error.message : '下載失敗')
  } finally {
    packBusy.value = false
  }
}

const imitateCount = computed(() => questions.value.filter((q) => q.mode === 'imitate').length)
</script>

<template>
  <main class="mx-auto max-w-5xl px-5 py-8">
    <header class="flex flex-wrap items-center justify-between gap-4">
      <div>
        <button class="text-sm text-slate-400 hover:text-white" @click="router.push('/')">
          ← 回首頁
        </button>
        <h1 class="mt-2 text-2xl font-black">題目與示範圖後台</h1>
        <p class="mt-1 text-sm text-slate-400">
          知道密碼的人都能在這裡新增題目、換示範圖。改動會立刻套用到之後開的房間。
        </p>
      </div>

      <div class="flex gap-2">
        <button class="btn-ghost px-4 py-2 text-sm" :disabled="loading" @click="load">
          {{ loading ? '載入中…' : '重新整理' }}
        </button>
        <button class="btn-primary px-4 py-2 text-sm" @click="openCreate">＋ 新增題目</button>
      </div>
    </header>

    <!-- 需要密碼時才顯示 -->
    <section v-if="needsToken || loadError" class="card mt-6">
      <h2 class="font-bold">後台密碼</h2>
      <p class="mt-1 text-xs text-slate-400">
        伺服器有設 ADMIN_TOKEN，要輸入才能新增題目或上傳圖片。密碼會存在這台裝置的瀏覽器裡。
      </p>
      <div class="mt-3 flex gap-2">
        <input
          v-model="token"
          type="password"
          class="field flex-1 py-2 text-sm"
          placeholder="輸入 ADMIN_TOKEN"
          @keyup.enter="saveToken"
        />
        <button class="btn-primary px-5 py-2 text-sm" @click="saveToken">套用</button>
      </div>
      <p v-if="loadError" class="mt-2 text-sm text-rose-300">{{ loadError }}</p>
    </section>

    <!-- 統計與篩選 -->
    <section class="card mt-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <p class="text-sm text-slate-300">
          共 <span class="font-bold">{{ questions.length }}</span> 題 ·
          自訂 <span class="font-bold text-blush-300">{{ counts.custom }}</span> 題 ·
          有圖 <span class="font-bold">{{ counts.withImage }}</span> 題 ·
          停用 <span class="font-bold text-slate-500">{{ counts.disabled }}</span> 題
        </p>

        <div class="flex flex-wrap gap-1.5">
          <button
            v-for="option in [
              { key: 'imitate', label: '模仿題' },
              { key: 'group', label: '團體題' },
              { key: 'solo', label: '單人題' },
              { key: 'custom', label: '我新增的' },
              { key: 'missing', label: '還沒有圖' },
              { key: 'all', label: '全部' },
            ]"
            :key="option.key"
            class="rounded-full px-3 py-1 text-xs font-medium transition"
            :class="
              filter === option.key
                ? 'bg-blush-500 text-white'
                : 'bg-white/5 text-slate-300 hover:bg-white/10'
            "
            @click="filter = option.key as typeof filter"
          >
            {{ option.label }}
          </button>
        </div>
      </div>

      <div v-if="filter === 'imitate'" class="mt-3 flex flex-wrap gap-1.5">
        <button
          v-for="category in ['all', ...IMITATE_CATEGORIES]"
          :key="category"
          class="rounded-full px-3 py-1 text-xs font-medium transition"
          :class="
            imitateCategory === category
              ? 'bg-white/20 text-white'
              : 'bg-white/5 text-slate-400 hover:bg-white/10'
          "
          @click="imitateCategory = category"
        >
          {{ category === 'all' ? '四篇全部' : CATEGORY_LABELS[category] }}
        </button>
      </div>

      <p v-if="storageDir" class="mt-2 text-xs text-slate-500">
        題目與圖片存放位置：<code>{{ storageDir }}</code>
      </p>
    </section>

    <!-- 題目包 -->
    <section class="card mt-4">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0 flex-1">
          <h2 class="font-bold">題目包（整批上傳／下載）</h2>
          <p class="mt-1 text-xs leading-relaxed text-slate-400">
            題目包是一個 zip：裡面一份 <code>pack.json</code> 列出題目，加上每一題的圖片。
            模仿模式的題目和圖都從這裡整批匯入，圖片直接存在伺服器上，不會進 Git。
            同一包重複匯入不會長出重複題，只會更新分類、出處並換上新圖。
          </p>
        </div>

        <div class="flex flex-wrap gap-2">
          <label
            class="btn-primary cursor-pointer px-4 py-2 text-sm"
            :class="{ 'pointer-events-none opacity-50': packBusy }"
          >
            {{ packBusy ? '處理中…' : '⬆ 匯入題目包 (.zip)' }}
            <input type="file" accept=".zip,application/zip" class="hidden" @change="pickPack" />
          </label>
          <button
            class="btn-ghost px-4 py-2 text-sm"
            :disabled="packBusy || !imitateCount"
            @click="downloadPack('imitate')"
          >
            ⬇ 下載模仿題目包
          </button>
          <button
            class="btn-ghost px-4 py-2 text-sm"
            :disabled="packBusy || !counts.custom"
            @click="downloadPack()"
          >
            ⬇ 下載全部自訂題
          </button>
        </div>
      </div>

      <div v-if="packResult" class="mt-3 rounded-xl bg-slate-900/60 px-3 py-2 text-sm">
        <p class="text-emerald-200">
          匯入完成：新增 {{ packResult.added }} 題 · 更新 {{ packResult.updated }} 題 · 存了
          {{ packResult.images }} 張圖<template v-if="packResult.skipped">
            · 跳過 {{ packResult.skipped }} 筆空白題目</template
          >
        </p>
        <ul v-if="packResult.warnings.length" class="mt-1 list-disc pl-5 text-xs text-amber-200">
          <li v-for="warning in packResult.warnings" :key="warning">{{ warning }}</li>
        </ul>
      </div>
    </section>

    <!-- 題目清單 -->
    <ul class="mt-6 grid gap-4 sm:grid-cols-2">
      <li
        v-for="question in visible"
        :key="question.id"
        class="card flex gap-4"
        :class="{ 'opacity-50': question.disabled }"
      >
        <button
          v-if="question.imageUrl"
          class="group relative grid h-28 w-36 shrink-0 cursor-zoom-in place-items-center overflow-hidden rounded-2xl bg-slate-900/70"
          title="點一下放大"
          @click="showPreview(question.id)"
        >
          <img
            :src="imageSrc(question)"
            :alt="`第 ${question.id} 題的示範圖`"
            class="max-h-full max-w-full object-contain"
          />
          <span
            class="absolute bottom-1 right-1 rounded-full bg-slate-950/80 px-2 py-0.5 text-[11px] text-slate-200 opacity-70 transition group-hover:opacity-100"
          >
            🔍 放大
          </span>
        </button>
        <div
          v-else
          class="grid h-28 w-36 shrink-0 place-items-center overflow-hidden rounded-2xl bg-slate-900/70"
        >
          <span class="text-xs text-slate-600">沒有圖</span>
        </div>

        <div class="flex min-w-0 flex-1 flex-col">
          <p class="flex flex-wrap items-center gap-1 text-xs text-slate-500">
            <span>#{{ question.id }}</span>
            <span class="rounded bg-white/5 px-1.5 py-0.5">
              {{ MODE_LABELS[question.mode] ?? question.mode }}
            </span>
            <span class="rounded bg-white/5 px-1.5 py-0.5">
              {{ CATEGORY_LABELS[question.category] ?? question.category }}
            </span>
            <span v-if="question.difficulty === 2" class="rounded bg-white/5 px-1.5 py-0.5">
              進階
            </span>
            <span v-if="question.isCustom" class="rounded bg-blush-500/25 px-1.5 py-0.5 text-blush-200">
              自訂
            </span>
            <span v-if="question.disabled" class="rounded bg-rose-500/25 px-1.5 py-0.5 text-rose-200">
              已停用
            </span>
          </p>

          <p class="mt-1 flex-1 text-sm leading-snug">
            {{ question.text }}
            <span v-if="question.credit" class="mt-0.5 block truncate text-[11px] text-slate-500">
              圖片：{{ question.credit }}
            </span>
          </p>

          <div class="mt-2 flex flex-wrap gap-1.5">
            <label
              class="btn-ghost cursor-pointer px-2.5 py-1.5 text-xs"
              :class="{ 'pointer-events-none opacity-50': busyId === question.id }"
            >
              {{ question.hasCustom ? '換圖' : '上傳圖' }}
              <input
                type="file"
                accept="image/png,image/jpeg,image/webp,image/svg+xml"
                class="hidden"
                @change="pick(question, $event)"
              />
            </label>

            <a
              v-if="question.hasCustom"
              class="btn-ghost px-2.5 py-1.5 text-xs"
              :href="imageSrc(question)"
              :download="`${question.id}-${question.text}`"
            >
              下載圖
            </a>

            <button
              v-if="question.hasCustom"
              class="btn-ghost px-2.5 py-1.5 text-xs"
              :disabled="busyId === question.id"
              @click="revert(question)"
            >
              {{ question.hasBuiltin ? '還原內建圖' : '移除圖' }}
            </button>

            <button
              v-if="question.isCustom"
              class="btn-ghost px-2.5 py-1.5 text-xs"
              :disabled="busyId === question.id"
              @click="openEdit(question)"
            >
              編輯
            </button>

            <button
              class="btn-ghost px-2.5 py-1.5 text-xs"
              :disabled="busyId === question.id"
              @click="toggleDisabled(question)"
            >
              {{ question.disabled ? '重新啟用' : '停用' }}
            </button>

            <button
              v-if="question.isCustom"
              class="btn-ghost px-2.5 py-1.5 text-xs text-rose-300"
              :disabled="busyId === question.id"
              @click="removeQuestion(question)"
            >
              刪除
            </button>
          </div>
        </div>
      </li>
    </ul>

    <p v-if="!loading && !visible.length" class="mt-8 text-center text-sm text-slate-400">
      這個篩選沒有題目。
    </p>

    <p class="mt-8 text-center text-xs leading-relaxed text-slate-500">
      內建題目是編譯在程式裡的，不能改也不能刪，但可以「停用」讓它不再被抽到。<br />
      你新增的題目與上傳的圖存在伺服器磁碟上。容器化部署若沒掛持久磁碟，重新部署會消失。
    </p>

    <!-- 看大圖：大小跟主畫面全螢幕對照原圖時一樣，方便檢查糊不糊、位置對不對 -->
    <div
      v-if="previewing"
      class="fixed inset-0 z-[60] flex flex-col items-center justify-center gap-3 bg-slate-950/95 p-6 sm:p-8"
      @click="previewId = 0"
    >
      <p class="text-center text-xl font-bold sm:text-2xl">{{ previewing.text }}</p>
      <img
        :key="previewing.id"
        :src="imageSrc(previewing)"
        :alt="`第 ${previewing.id} 題的示範圖`"
        class="max-h-[70vh] max-w-full rounded-3xl object-contain"
        @load="onPreviewLoad"
      />
      <p v-if="previewing.credit" class="max-w-full truncate text-xs text-slate-500">
        圖片：{{ previewing.credit }}
      </p>
      <p class="text-xs" :class="previewTooSmall ? 'text-amber-300' : 'text-slate-500'">
        #{{ previewing.id }} · 第 {{ previewIndex + 1 }} / {{ withImage.length }} 張
        <template v-if="previewSize.width">
          · 原圖 {{ previewSize.width }}×{{ previewSize.height }} px
        </template>
        <template v-if="previewTooSmall">· 原圖偏小，投到大螢幕會糊，建議換一張</template>
      </p>
      <div class="flex flex-wrap items-center justify-center gap-2" @click.stop>
        <button class="btn-ghost px-4 py-2 text-sm" :disabled="withImage.length < 2" @click="stepPreview(-1)">
          ← 上一張
        </button>
        <label class="btn-ghost cursor-pointer px-4 py-2 text-sm" :class="{ 'opacity-50': busyId === previewing.id }">
          換圖
          <input
            type="file"
            accept="image/jpeg,image/png,image/webp,image/svg+xml"
            class="hidden"
            :disabled="busyId === previewing.id"
            @change="pick(previewing, $event)"
          />
        </label>
        <button class="btn-ghost px-4 py-2 text-sm" :disabled="withImage.length < 2" @click="stepPreview(1)">
          下一張 →
        </button>
        <button class="btn-ghost px-4 py-2 text-sm" @click="previewId = 0">關閉</button>
      </div>
      <p class="text-xs text-slate-600">鍵盤 ← → 切換、Esc 關閉，點空白處也會關</p>
    </div>

    <!-- 新增／編輯題目 -->
    <div
      v-if="editorOpen"
      class="fixed inset-0 z-[70] flex items-center justify-center bg-slate-950/90 p-5 backdrop-blur"
      @click.self="editorOpen = false"
    >
      <div class="card w-full max-w-lg">
        <h2 class="text-xl font-bold">{{ editingId ? '編輯題目' : '新增題目' }}</h2>

        <label class="mt-4 block">
          <span class="text-sm text-slate-300">題目內容</span>
          <textarea
            v-model="draft.text"
            class="field mt-2 h-24 resize-none py-2 text-sm"
            maxlength="80"
            :placeholder="draft.mode === 'imitate' ? '例如：模仿魯夫的招牌大笑' : '例如：全體比出勝利手勢，一個都不能歪'"
          />
          <span class="mt-1 block text-right text-xs text-slate-500">
            {{ draft.text.length }} / 80
          </span>
        </label>

        <div class="mt-2 grid gap-3 sm:grid-cols-3">
          <label class="block">
            <span class="text-sm text-slate-300">模式</span>
            <select
              v-model="draft.mode"
              class="field mt-2 py-2 text-sm"
              :disabled="Boolean(editingId)"
            >
              <option value="solo">單人</option>
              <option value="group">團體</option>
              <option value="imitate">模仿</option>
            </select>
          </label>

          <label class="block">
            <span class="text-sm text-slate-300">分類</span>
            <select v-model="draft.category" class="field mt-2 py-2 text-sm">
              <option v-for="c in categoryOptions" :key="c" :value="c">
                {{ CATEGORY_LABELS[c] ?? c }}
              </option>
            </select>
          </label>

          <label class="block">
            <span class="text-sm text-slate-300">難度</span>
            <select v-model.number="draft.difficulty" class="field mt-2 py-2 text-sm">
              <option :value="1">基礎</option>
              <option :value="2">進階</option>
            </select>
          </label>
        </div>

        <label v-if="!editingId" class="mt-3 block">
          <span class="text-sm text-slate-300">
            {{ draft.mode === 'imitate' ? '要模仿的圖' : '示範圖（選填）' }}
          </span>
          <input
            type="file"
            accept="image/png,image/jpeg,image/webp,image/svg+xml"
            class="mt-2 block w-full text-xs text-slate-400 file:mr-3 file:rounded-lg file:border-0 file:bg-white/10 file:px-3 file:py-2 file:text-slate-200"
            @change="pickDraftImage"
          />
          <span v-if="draft.mode === 'imitate' && !draftImage" class="mt-1 block text-xs text-amber-200">
            模仿題沒有圖就只剩文字，記得附上（也可以新增後再到清單上傳）。
          </span>
        </label>

        <label class="mt-3 block">
          <span class="text-sm text-slate-300">圖片出處（選填）</span>
          <input
            v-model="draft.credit"
            class="field mt-2 py-2 text-sm"
            maxlength="120"
            placeholder="例如：Edvard Munch（公有領域）、© 作者／出版社"
          />
          <span class="mt-1 block text-xs text-slate-500">會用小字顯示在主畫面的圖片下方。</span>
        </label>

        <p v-if="editingId" class="mt-2 text-xs text-slate-500">
          模式不能改 —— 改了的話已經排進舊房間的題目會對不上。要換模式請刪掉重新新增。
        </p>

        <div class="mt-5 flex gap-3">
          <button class="btn-ghost flex-1 py-3" @click="editorOpen = false">取消</button>
          <button class="btn-primary flex-[2] py-3" @click="saveDraft">
            {{ editingId ? '儲存' : '新增' }}
          </button>
        </div>
      </div>
    </div>
  </main>
</template>
