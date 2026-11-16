<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import QuestionPicker from '@/components/QuestionPicker.vue'
import { useSocketStore } from '@/stores/socket'
import { useUIStore } from '@/stores/ui'
import MaxWinnersField from '@/components/MaxWinnersField.vue'
import OpeningSettings from '@/components/OpeningSettings.vue'
import RandomSettings from '@/components/RandomSettings.vue'
import ResultSecondsField from '@/components/ResultSecondsField.vue'
import VoteSettingsField from '@/components/VoteSettingsField.vue'
import { fetchQuestionBank } from '@/services/api'
import { categoriesFor, type GameMode, type RoomSetup } from '@/types'

const router = useRouter()
const socket = useSocketStore()
const ui = useUIStore()

const setup = reactive<RoomSetup>({
  hostName: '主持人',
  mode: 'solo',
  questionMode: 'random',
  totalQuestions: 10,
  questionTimeLimit: 60,
  difficulty: 'mixed',
  questionIds: [],
  customQuestions: [],
  categories: [],
  maxWinners: 5,
  resultSeconds: 2,
  voteMode: false,
  voteCandidates: 5,
  voteSeconds: 30,
  requireNickname: false,
  practiceRound: true,
  practiceText: '',
  gameIntro: true,
})

const submitting = ref(false)

const MODE_CARDS: { key: GameMode; emoji: string; label: string; hint: string }[] = [
  { key: 'solo', emoji: '🙋', label: '單人', hint: '每個人各自拍一張，比誰最會擺。' },
  { key: 'group', emoji: '👯', label: '團體', hint: '全場一起入鏡的合體照，得獎全員加分。' },
  { key: 'imitate', emoji: '🎭', label: '模仿', hint: '主畫面秀出一張圖，比誰把表情學得最像。' },
]

// 模仿模式的題目都帶圖、沒有內建題，全部來自後台。題庫是空的就開不了，
// 與其讓房主開出一間沒題目的房，在這裡先講清楚要去後台匯入。
const imitateCount = ref<number | null>(null)
const imitateEmpty = computed(() => setup.mode === 'imitate' && imitateCount.value === 0)

watch(
  () => setup.mode,
  async (mode) => {
    // 另一個模式勾的分類在這個模式不存在，留著會抽不到題
    setup.categories = setup.categories.filter((c) => categoriesFor(mode).includes(c))
    setup.questionIds = []

    if (mode !== 'imitate') return
    try {
      imitateCount.value = (await fetchQuestionBank('imitate')).length
    } catch {
      imitateCount.value = null // 查不到就不擋，交給伺服器
    }
  },
)

const customCount = computed(() => setup.questionIds.length + setup.customQuestions.length)

const canSubmit = computed(() => {
  if (setup.questionMode === 'custom') return customCount.value > 0
  return setup.totalQuestions > 0
})

const create = () => {
  if (imitateEmpty.value) {
    ui.showError('模仿題庫還是空的，請先到後台匯入題目包')
    return
  }
  if (!canSubmit.value) {
    ui.showError('自選題目模式至少要選一題')
    return
  }
  submitting.value = true
  socket.createRoom(setup)

  // 後端回 ROOM_CREATED 就會自動導到大廳；沒回應時把按鈕解鎖讓使用者重試
  setTimeout(() => (submitting.value = false), 4000)
}
</script>

<template>
  <main class="mx-auto max-w-lg px-5 py-8">
    <button class="text-sm text-slate-400 hover:text-white" @click="router.push('/')">← 回首頁</button>
    <h1 class="mt-3 text-2xl font-black">開一間房</h1>
    <p class="mt-1 text-sm text-slate-400">這台裝置會變成主畫面，建議開在電視或筆電上。</p>

    <div class="mt-6 space-y-4">
      <!-- 模式 -->
      <section class="card">
        <h2 class="font-bold">遊戲模式</h2>
        <div class="mt-3 grid grid-cols-3 gap-2 sm:gap-3">
          <button
            v-for="card in MODE_CARDS"
            :key="card.key"
            class="rounded-2xl border p-3 text-left transition sm:p-4"
            :class="
              setup.mode === card.key
                ? 'border-blush-400 bg-blush-500/15'
                : 'border-white/10 bg-white/5 hover:bg-white/10'
            "
            @click="setup.mode = card.key"
          >
            <div class="text-2xl">{{ card.emoji }}</div>
            <div class="mt-1 font-bold">{{ card.label }}</div>
            <p class="mt-1 text-xs leading-relaxed text-slate-400">{{ card.hint }}</p>
          </button>
        </div>

        <p
          v-if="imitateEmpty"
          class="mt-3 rounded-xl bg-amber-500/15 px-3 py-2 text-xs leading-relaxed text-amber-100"
        >
          模仿題庫還是空的。模仿題每一題都要配一張圖，請先到
          <RouterLink to="/admin" class="font-bold underline">後台</RouterLink>
          匯入題目包（或自己新增題目並上傳圖片），再回來開房。
        </p>
        <p v-else-if="setup.mode === 'imitate' && imitateCount" class="mt-3 text-xs text-slate-500">
          模仿題庫目前有 {{ imitateCount }} 題。
        </p>
      </section>

      <!-- 出題方式 -->
      <section class="card">
        <h2 class="font-bold">出題方式</h2>
        <div class="mt-3 flex gap-2">
          <button
            class="flex-1 rounded-2xl px-4 py-2.5 text-sm font-semibold transition"
            :class="
              setup.questionMode === 'random'
                ? 'bg-blush-500 text-white'
                : 'bg-white/5 text-slate-300 hover:bg-white/10'
            "
            @click="setup.questionMode = 'random'"
          >
            隨機抽題
          </button>
          <button
            class="flex-1 rounded-2xl px-4 py-2.5 text-sm font-semibold transition"
            :class="
              setup.questionMode === 'custom'
                ? 'bg-blush-500 text-white'
                : 'bg-white/5 text-slate-300 hover:bg-white/10'
            "
            @click="setup.questionMode = 'custom'"
          >
            自選題目與順序
          </button>
        </div>

        <RandomSettings
          v-if="setup.questionMode === 'random'"
          v-model:total="setup.totalQuestions"
          v-model:categories="setup.categories"
          v-model:difficulty="setup.difficulty"
          :mode="setup.mode"
          class="mt-4"
        />
      </section>

      <!-- 自選題目 -->
      <QuestionPicker
        v-if="setup.questionMode === 'custom'"
        :mode="setup.mode"
        :question-ids="setup.questionIds"
        :custom-questions="setup.customQuestions"
        @update:question-ids="setup.questionIds = $event"
        @update:custom-questions="setup.customQuestions = $event"
      />

      <!-- 其他設定 -->
      <section class="card space-y-4">
        <h2 class="font-bold">其他設定</h2>

        <label class="block">
          <span class="text-sm text-slate-300">每題拍照時間：{{ setup.questionTimeLimit }} 秒</span>
          <input
            v-model.number="setup.questionTimeLimit"
            type="range"
            min="15"
            max="180"
            step="5"
            class="mt-2 w-full accent-blush-500"
          />
        </label>

        <MaxWinnersField v-model="setup.maxWinners" />

        <ResultSecondsField v-model="setup.resultSeconds" />

        <VoteSettingsField
          v-model:enabled="setup.voteMode"
          v-model:candidates="setup.voteCandidates"
          v-model:seconds="setup.voteSeconds"
        />

        <label class="block">
          <span class="text-sm text-slate-300">主持人名稱</span>
          <input v-model="setup.hostName" class="field mt-2 py-2 text-sm" maxlength="16" />
        </label>

        <OpeningSettings
          v-model:intro="setup.gameIntro"
          v-model:practice="setup.practiceRound"
          v-model:practice-text="setup.practiceText"
          :mode="setup.mode"
        />

        <button
          class="flex w-full items-center justify-between gap-4 rounded-2xl bg-slate-900/60 px-4 py-3 text-left"
          @click="setup.requireNickname = !setup.requireNickname"
        >
          <span>
            <span class="text-sm font-semibold">玩家需自行取名</span>
            <span class="mt-0.5 block text-xs leading-relaxed text-slate-400">
              關閉時掃碼直接入場，系統自動配可愛暱稱（可在大廳自己改）
            </span>
          </span>
          <span
            class="relative h-6 w-11 shrink-0 rounded-full transition"
            :class="setup.requireNickname ? 'bg-blush-500' : 'bg-white/15'"
          >
            <span
              class="absolute top-0.5 h-5 w-5 rounded-full bg-white transition-all"
              :class="setup.requireNickname ? 'left-[22px]' : 'left-0.5'"
            />
          </span>
        </button>
      </section>

      <button class="btn-primary w-full py-4 text-lg" :disabled="submitting || imitateEmpty" @click="create">
        {{ submitting ? '建立中…' : '建立房間' }}
      </button>
    </div>
  </main>
</template>
