<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { api } from '../api/client'
import PageHeader from '../components/PageHeader.vue'
import ViewFeedback from '../components/ViewFeedback.vue'

type Option = { id: string; label: string }
type SeriesMode = 'random' | 'anime' | 'realism'
type LookKind = 'outfit' | 'occupation'
const clothingLevels = [
  { value: '露', label: '露' },
  { value: '半', label: '半' },
  { value: '包', label: '包' },
  { value: 'random', label: '随机' },
] as const
type ClothingLevel = typeof clothingLevels[number]['value']
const poseSources = [
  { value: '', label: '跟随 NSFW' },
  { value: 'normal', label: '普通姿势' },
  { value: 'nsfw', label: 'NSFW 姿势' },
] as const
type Look = Option & {
  kind: LookKind
  defaultScene: string
  scenes: string[]
  clothingLevels: string[]
  nsfwClothingLevels?: string[]
}
type Scene = Option & { hasNsfwPoses?: boolean }
type Trigger = { id: number; name: string; text: string }
type Options = {
  people: Option[]
  faces: Option[]
  bodies: Option[]
  looks: Look[]
  scenes: Scene[]
  triggers: Trigger[]
  maxCount: number
  maxTriggers: number
}
type Entry = { id: string; title: string; desc: string; positive: string; negative: string }
type Preview = {
  group: string
  requested: number
  /** 单套服装可搭配的拍摄参数组合数 */
  rounds: number
  /** 本次展开的套装数 */
  outfits: number
  /** 因超过字符上限被丢弃的条目数 */
  lengthDropped: number
  entries: Entry[]
  selection: { mode: 'anime' | 'realism'; look: string; scene: string }
}
type ImportResult = { group_name: string; inserted: number; skipped_duplicates: number }

const options = ref<Options>()
const mode = ref<SeriesMode>('random')
const loading = ref(true)
const loadError = ref('')
let optionsRequest: AbortController | undefined
const personId = ref('random')
const faceId = ref('random')
const bodyId = ref('random')
const kind = ref<LookKind | 'random'>('random')
const lookId = ref('random')
const sceneId = ref('random')
const clothingLevel = ref<ClothingLevel>('random')
const nsfw = ref(false)
const poseSource = ref<'' | 'normal' | 'nsfw'>('')
const count = ref<number | undefined>(10)
const triggerIds = ref<number[]>([])

const looks = computed(() => options.value?.looks.filter(look => kind.value === 'random' || look.kind === kind.value) ?? [])
const matchingLooks = computed(() => looks.value.filter(look => lookId.value === 'random' || look.id === lookId.value))
const scenes = computed(() => {
  const sceneIds = new Set(matchingLooks.value.flatMap(look => look.scenes))
  return options.value?.scenes.filter(scene => sceneIds.has(scene.id)) ?? []
})
const sceneLooks = computed(() =>
  matchingLooks.value.filter(look => sceneId.value === 'random' || look.scenes.includes(sceneId.value)))
const nsfwClothingLevels = computed(() => sceneLooks.value.flatMap(look => look.nsfwClothingLevels ?? []))
// NSFW 打开时档位只认 NSFW 池自己声明的那些：常规档位（尤其「包」）在露点语境下
// 不存在，混进来会让后端静默回落到常规套装。
const availableClothingLevels = computed(() =>
  nsfw.value
    ? nsfwClothingLevels.value
    : sceneLooks.value.flatMap(look => look.clothingLevels))
const clothingLevelAvailable = computed(() =>
  clothingLevel.value === 'random' || availableClothingLevels.value.includes(clothingLevel.value))
const hasNSFWContent = computed(() =>
  scenes.value.some(scene => (sceneId.value === 'random' || scene.id === sceneId.value) && scene.hasNsfwPoses) ||
  (clothingLevel.value === 'random' ? nsfwClothingLevels.value.length > 0 : nsfwClothingLevels.value.includes(clothingLevel.value)))

const preview = ref<Preview>()
const imported = ref<ImportResult>()
const generating = ref(false)
const importing = ref(false)
const error = ref('')
const busy = computed(() => generating.value || importing.value)
/** 内置 LoRA 的固定 id，后端用 -1 表示「不属于库里任何一条」。 */
const presetTriggerId = -1
/** 随机画风下选了真人穿搭/场景，却又挂了只有 Anime 才有的内置 LoRA。 */
const presetConflict = computed(() => mode.value === 'random' && triggerIds.value.includes(presetTriggerId) &&
  (lookId.value.startsWith('realism:') || sceneId.value.startsWith('realism:')))
const canGenerate = computed(() => {
  const quantity = count.value ?? 0
  return !!(options.value && sceneLooks.value.length && clothingLevelAvailable.value && !presetConflict.value &&
    Number.isInteger(quantity) && quantity > 0 && quantity <= options.value.maxCount)
})
/** 产出不足时说明瓶颈在组合空间还是长度闸门，别把原因笼统归到字符上限。 */
const shortfall = computed(() => {
  const batch = preview.value
  if (!batch) return ''
  let message = '当前组合共 ' + batch.outfits + ' 套服装 × ' + batch.rounds +
    ' 组拍摄参数，最终只拼出 ' + batch.entries.length + ' 条。'
  if (batch.lengthDropped > 0) message += '另有 ' + batch.lengthDropped + ' 条因超过 1500 字符被丢弃。'
  return message + '可换一套穿搭或场景，或调低数量。'
})

const showTriggerForm = ref(false)
const triggerName = ref('')
const triggerText = ref('')
const savingTrigger = ref(false)
const triggerError = ref('')

/**
 * 换画风时正在迁移已选 id，先让两个自动纠偏的 watch 闭嘴：
 * 否则它们会拿旧 id 去比对新词池，把用户挑好的搭配清回随机。
 */
let reconciling = false
watch(looks, available => {
  if (reconciling) return
  if (lookId.value !== 'random' && !available.some(look => look.id === lookId.value)) lookId.value = 'random'
}, { flush: 'sync' })
watch(scenes, available => {
  if (reconciling) return
  if (sceneId.value !== 'random' && !available.some(scene => scene.id === sceneId.value)) sceneId.value = 'random'
}, { flush: 'sync' })
// 切到 NSFW 后「包」这类常规档位会失效，残留的旧选择要退回随机，免得看着可选却生成失败。
watch([availableClothingLevels, nsfw], () => {
  if (clothingLevel.value !== 'random' && !availableClothingLevels.value.includes(clothingLevel.value)) {
    clothingLevel.value = 'random'
  }
  if (!nsfw.value && poseSource.value === 'nsfw') poseSource.value = ''
})
watch([mode, personId, faceId, bodyId, kind, lookId, sceneId, clothingLevel, nsfw, poseSource, count, triggerIds], () => {
  preview.value = undefined
  imported.value = undefined
  error.value = ''
})

/** random 画风的 id 带 anime:/realism: 前缀，单画风模式不带；比对时先剥前缀。 */
const baseId = (id: string) => {
  const cut = id.indexOf(':')
  return cut === -1 ? id : id.slice(cut + 1)
}

function pickId(items: { id: string }[], current: string) {
  if (current === 'random') return 'random'
  if (items.some(item => item.id === current)) return current
  const hit = items.find(item => baseId(item.id) === baseId(current))
  return hit ? hit.id : 'random'
}

/** 新词池到达后按去前缀的 id 迁移已选的穿搭与场景。 */
function reconcileSelection(next: Options) {
  const kindLooks = next.looks.filter(look => kind.value === 'random' || look.kind === kind.value)
  const nextLookId = pickId(kindLooks, lookId.value)
  const scopedLooks = kindLooks.filter(look => nextLookId === 'random' || look.id === nextLookId)
  const sceneIds = new Set(scopedLooks.flatMap(look => look.scenes))
  const nextSceneId = pickId(next.scenes.filter(scene => sceneIds.has(scene.id)), sceneId.value)
  reconciling = true
  options.value = next
  lookId.value = nextLookId
  sceneId.value = nextSceneId
  reconciling = false
}

async function loadOptions() {
  optionsRequest?.abort()
  const request = new AbortController()
  optionsRequest = request
  loading.value = true
  loadError.value = ''
  try {
    const result = await api<Options>('/api/series/options?mode=' + mode.value, { signal: request.signal })
    if (request.signal.aborted) return
    // 保留旧词池直到新数据到达：切换画风时表单不闪回骨架屏，已选搭配也不会被清空。
    reconcileSelection(result)
  } catch (err) {
    if (!request.signal.aborted) loadError.value = err instanceof Error ? err.message : '词池加载失败'
  } finally {
    if (optionsRequest === request) {
      optionsRequest = undefined
      loading.value = false
    }
  }
}
watch(mode, () => {
  nsfw.value = false
  triggerIds.value = []
  void loadOptions()
}, { immediate: true })
onBeforeUnmount(() => optionsRequest?.abort())

async function generate() {
  // 换画风途中词池还是旧的那份，带着新 mode 提交会落到错位的 look/scene。
  if (!canGenerate.value || busy.value || loading.value) return
  generating.value = true
  preview.value = undefined
  imported.value = undefined
  error.value = ''
  try {
    preview.value = await api<Preview>('/api/series/preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        mode: mode.value, kind: kind.value,
        personId: personId.value,
        faceId: faceId.value, bodyId: bodyId.value, lookId: lookId.value,
        sceneId: sceneId.value, clothingLevel: clothingLevel.value, nsfw: nsfw.value,
        poseSource: poseSource.value,
        count: count.value, triggerIds: triggerIds.value,
      }),
    })
  } catch (err) {
    error.value = err instanceof Error ? err.message : '生成失败'
  } finally {
    generating.value = false
  }
}

async function saveTrigger() {
  if (!options.value || savingTrigger.value || !triggerName.value.trim() || !triggerText.value.trim()) return
  savingTrigger.value = true
  triggerError.value = ''
  try {
    const saved = await api<Trigger>('/api/series/triggers', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: triggerName.value, text: triggerText.value }),
    })
    const position = options.value.triggers.findIndex(trigger => trigger.id === saved.id)
    if (position === -1) options.value.triggers.push(saved)
    else options.value.triggers[position] = saved
    triggerName.value = ''
    triggerText.value = ''
    showTriggerForm.value = false
  } catch (err) {
    triggerError.value = err instanceof Error ? err.message : '触发词保存失败'
  } finally {
    savingTrigger.value = false
  }
}

const showTriggerManager = ref(false)
const deletingTriggerId = ref<number>()
const triggerDeleteError = ref('')
/** 内置 LoRA（id 为 -1）不在库里，管理列表只列用户自己存的。 */
const savedTriggers = computed(() => options.value?.triggers.filter(trigger => trigger.id > 0) ?? [])

async function deleteTrigger(trigger: Trigger) {
  if (deletingTriggerId.value !== undefined) return
  deletingTriggerId.value = trigger.id
  triggerDeleteError.value = ''
  try {
    await api<{ deleted: number }>('/api/series/triggers/' + trigger.id, { method: 'DELETE' })
    if (options.value) options.value.triggers = options.value.triggers.filter(item => item.id !== trigger.id)
    // 已选中的那条要一起摘掉，否则提交时会带上一个不存在的 id。
    triggerIds.value = triggerIds.value.filter(id => id !== trigger.id)
  } catch (err) {
    triggerDeleteError.value = err instanceof Error ? err.message : '触发词删除失败'
  } finally {
    deletingTriggerId.value = undefined
  }
}

async function importPreview() {
  const batch = preview.value
  if (!batch?.entries.length || busy.value || imported.value) return
  importing.value = true
  error.value = ''
  try {
    imported.value = await api<ImportResult>('/api/json-files/import-text', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ filename: batch.group, content: JSON.stringify({ entries: batch.entries }) }),
    })
  } catch (err) {
    error.value = err instanceof Error ? err.message : '导入失败'
  } finally {
    importing.value = false
  }
}
</script>

<template>
  <PageHeader title="系列生成" description="为同一人物搭配穿搭和场景，批量生成 MOSS 提示词。" />

  <el-radio-group v-model="mode" aria-label="画风" class="series-mode" :disabled="busy || savingTrigger || loading">
    <el-radio-button value="random">随机画风</el-radio-button>
    <el-radio-button value="anime">Anime</el-radio-button>
    <el-radio-button value="realism">真人</el-radio-button>
  </el-radio-group>

  <ViewFeedback v-if="loading && !options" kind="loading" message="正在加载词池" />
  <ViewFeedback v-else-if="!options && loadError" kind="error" :message="loadError">
    <el-button size="small" @click="loadOptions">重试</el-button>
  </ViewFeedback>

  <template v-else-if="options">
    <ViewFeedback v-if="loadError" kind="error" :message="loadError">
      <el-button size="small" @click="loadOptions">重试</el-button>
    </ViewFeedback>
    <section class="card">
      <div class="card-body">
        <el-form label-position="top" :disabled="busy || loading" @submit.prevent="generate">
          <div class="series-form">
            <el-form-item label="人物">
              <el-select v-model="personId" aria-label="人物">
                <el-option value="random" label="随机" />
                <el-option v-for="person in options.people" :key="person.id" :label="person.label" :value="person.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="脸">
              <el-select v-model="faceId">
                <el-option v-for="face in options.faces" :key="face.id" :label="face.label" :value="face.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="身材">
              <el-select v-model="bodyId">
                <el-option value="random" label="随机" />
                <el-option v-for="body in options.bodies" :key="body.id" :label="body.label" :value="body.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="穿搭或职业">
              <el-radio-group v-model="kind" class="look-kind">
                <el-radio-button value="random">随机类型</el-radio-button>
                <el-radio-button value="outfit">按穿搭选</el-radio-button>
                <el-radio-button value="occupation">按职业选</el-radio-button>
              </el-radio-group>
              <el-select v-model="lookId" filterable aria-label="穿搭或职业">
                <el-option value="random" label="随机" />
                <el-option v-for="look in looks" :key="look.id" :label="look.label" :value="look.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="场景">
              <el-select v-model="sceneId" filterable>
                <el-option value="random" label="随机" />
                <el-option v-for="scene in scenes" :key="scene.id" :label="scene.label" :value="scene.id" />
              </el-select>
            </el-form-item>
            <el-form-item label="衣服程度">
              <el-select v-model="clothingLevel" aria-label="衣服程度">
                <el-option v-for="level in clothingLevels" :key="level.value" :value="level.value"
                  :label="level.label" :disabled="level.value !== 'random' && !availableClothingLevels.includes(level.value)" />
              </el-select>
              <small v-if="!clothingLevelAvailable" class="muted">当前穿搭或职业缺少所选档位的套装</small>
            </el-form-item>
            <el-form-item label="生成数量">
              <el-input-number v-model="count" :min="1" :max="options.maxCount" :step="1" :precision="0" />
            </el-form-item>
            <el-form-item label="NSFW">
              <el-select v-model="nsfw" aria-label="NSFW">
                <el-option :value="false" label="常规" />
                <el-option :value="true" label="NSFW" />
              </el-select>
              <small v-if="nsfw && !hasNSFWContent" class="muted nsfw-help">当前组合没有 NSFW 套装或专用姿势</small>
            </el-form-item>
            <el-form-item v-if="nsfw" label="姿势来源">
              <el-select v-model="poseSource" aria-label="姿势来源">
                <el-option v-for="item in poseSources" :key="item.value" :value="item.value" :label="item.label" />
              </el-select>
            </el-form-item>
            <el-form-item label="LoRA 触发词" class="wide-field">
              <div class="trigger-selection">
                <el-select v-model="triggerIds" multiple filterable collapse-tags collapse-tags-tooltip
                  :multiple-limit="options.maxTriggers" placeholder="按需选择触发词">
                  <el-option v-for="trigger in options.triggers" :key="trigger.id" :label="trigger.name" :value="trigger.id">
                    <span :title="trigger.text">{{ trigger.name }}</span>
                  </el-option>
                </el-select>
                <el-button native-type="button" @click="showTriggerForm = true">新增</el-button>
                <el-button native-type="button" @click="showTriggerManager = true">管理</el-button>
              </div>
              <small v-if="presetConflict" class="muted nsfw-help">
                内置 LoRA 仅适用于 Anime：请取消该触发词，或改选 Anime 的穿搭与场景
              </small>
            </el-form-item>
          </div>
          <el-button type="primary" native-type="submit" :disabled="!canGenerate || busy || loading" :loading="generating">
            生成预览
          </el-button>
        </el-form>
      </div>
    </section>

    <ViewFeedback v-if="error" kind="error" :message="error" />

    <section v-if="preview" class="card series-preview">
      <div class="card-header preview-header">
        <h2>系列预览 · {{ preview.entries.length }} 条</h2>
        <el-button type="primary" :disabled="!preview.entries.length || busy || !!imported"
          :loading="importing" @click="importPreview">导入提示词库</el-button>
      </div>
      <div class="card-body">
        <p class="muted">{{ preview.selection.mode === 'anime' ? 'Anime' : '真人' }} · {{ preview.selection.look }} · {{ preview.selection.scene }}</p>
        <ViewFeedback v-if="preview.entries.length < preview.requested" kind="warning" :message="shortfall" />
        <ViewFeedback v-if="imported" kind="success"
          :message="'已导入 ' + imported.inserted + ' 条，跳过 ' + imported.skipped_duplicates + ' 条重复提示词。'">
          <RouterLink :to="{ path: '/prompts', query: { group: imported.group_name } }">查看此分组</RouterLink>
        </ViewFeedback>
        <details v-for="entry in preview.entries" :key="entry.id" class="preview-entry">
          <summary>
            <strong>{{ entry.title }}</strong>
            <span>{{ entry.desc }}</span>
          </summary>
          <h3>正向</h3>
          <p>{{ entry.positive }}</p>
          <h3>负向</h3>
          <p>{{ entry.negative }}</p>
        </details>
      </div>
    </section>

    <el-dialog v-model="showTriggerForm" title="新增 LoRA 触发词" width="min(480px, 92vw)"
      :close-on-click-modal="!savingTrigger" :close-on-press-escape="!savingTrigger" :show-close="!savingTrigger">
      <el-form label-position="top" :disabled="savingTrigger" @submit.prevent="saveTrigger">
        <el-form-item label="显示名称">
          <el-input v-model="triggerName" maxlength="60" />
        </el-form-item>
        <el-form-item label="完整触发词">
          <el-input v-model="triggerText" maxlength="240" />
        </el-form-item>
        <ViewFeedback v-if="triggerError" kind="error" :message="triggerError" />
        <el-button type="primary" native-type="submit" :loading="savingTrigger"
          :disabled="!triggerName.trim() || !triggerText.trim()">保存</el-button>
      </el-form>
    </el-dialog>

    <el-dialog v-model="showTriggerManager" title="管理 LoRA 触发词" width="min(560px, 92vw)">
      <ViewFeedback v-if="!savedTriggers.length" kind="info" message="还没有保存过触发词，用表单旁的「新增」添加。" />
      <ul v-else class="trigger-list">
        <li v-for="trigger in savedTriggers" :key="trigger.id">
          <div class="trigger-list-text">
            <strong>{{ trigger.name }}</strong>
            <span>{{ trigger.text }}</span>
          </div>
          <el-button type="danger" plain size="small" :loading="deletingTriggerId === trigger.id"
            :disabled="deletingTriggerId !== undefined" @click="deleteTrigger(trigger)">删除</el-button>
        </li>
      </ul>
      <ViewFeedback v-if="triggerDeleteError" kind="error" :message="triggerDeleteError" />
    </el-dialog>
  </template>
</template>

<style scoped>
.series-mode { margin-bottom: 16px; }
.series-form { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); column-gap: 16px; }
.look-kind { margin-bottom: 8px; }
.nsfw-help { width: 100%; }
.wide-field { grid-column: 1 / -1; }
.trigger-selection { width: 100%; display: flex; align-items: flex-start; gap: 8px; flex-wrap: wrap; }
.trigger-selection .el-select { flex: 1; min-width: 0; }
.series-preview { margin-top: 16px; }
.preview-header { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.preview-header h2 { margin: 0; }
.preview-entry { padding: 10px 0; }
.preview-entry + .preview-entry { border-top: 1px solid var(--el-border-color-light); }
.preview-entry summary { cursor: pointer; overflow-wrap: anywhere; }
.preview-entry summary span { margin-left: 8px; }
.preview-entry h3 { margin: 12px 0 4px; }
.preview-entry p { margin: 0; overflow-wrap: anywhere; }
.trigger-list { list-style: none; margin: 0; padding: 0; }
.trigger-list li { display: flex; align-items: center; gap: 12px; padding: 10px 0; }
.trigger-list li + li { border-top: 1px solid var(--el-border-color-light); }
.trigger-list-text { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.trigger-list-text span { color: var(--c-text-muted); font-size: 12px; overflow-wrap: anywhere; }
@media (max-width: 720px) {
  .series-form { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 440px) {
  .series-form { grid-template-columns: 1fr; }
}
</style>
