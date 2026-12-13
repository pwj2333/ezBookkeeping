<template>
    <section class="assistant-panel">
        <header><h1>AI 助手</h1><p>可以直接提问、查账或交代任务。需要补充时只要回答缺少的内容，发“？”可查进度。</p></header>
        <p v-if="error" class="notice error" role="alert">{{ error }}</p>
        <p v-if="notice" class="notice" role="status">{{ notice }}</p>
        <nav aria-label="AI 助手页面"><button v-for="item in tabs" :key="item.key" type="button" :aria-pressed="tab === item.key" @click="tab = item.key">{{ item.name }}</button></nav>

        <template v-if="tab === 'chat'">
            <p v-if="!status?.enabled" class="notice">AI 尚未启用。请由实例管理员在模型连接中配置。</p>
            <p v-else-if="status.adminDirectWrite" class="notice">管理员直接执行已开启。明确的修改、删除和批量操作会立即生效。票据和账单会先预览，请核对后回复“确认导入”。</p>
            <div class="toolbar"><button type="button" @click="newSession">新对话</button><button type="button" :disabled="loading" @click="refresh">刷新记录</button><span>会话时区：{{ timezone }}</span></div>
            <div class="conversation" aria-live="polite" aria-label="对话与执行结果">
                <p v-if="!conversation.length" class="empty">例如：“查一下这个月餐饮花了多少钱”，或“今天午饭 35 元，用现金支付”。</p>
                <article v-for="entry in conversation" :key="entry.task.id" class="turn">
                    <p class="user-message">{{ entry.task.input }}</p>
                    <p class="task-state">{{ stateLabel(entry.task.status) }}</p>
                    <p class="assistant-message">{{ entry.task.output || '正在处理，请稍候…' }}</p>
                    <template v-for="operation in entry.operations" :key="operation.id">
                        <div v-if="operation.status === 'waiting'" class="confirmation">
                            <strong>需要你确认：{{ operation.description || operation.name }}</strong>
                            <p>请核对上面的操作摘要；也可以在输入框补充或修改。</p>
                            <button type="button" :disabled="busy" @click="confirm(operation.id, true)">确认执行</button>
                            <button type="button" :disabled="busy" @click="confirm(operation.id, false)">取消</button>
                        </div>
                        <details><summary>{{ operation.description || operation.name }} · {{ stateLabel(operation.status) }} · 技术详情</summary><pre>{{ pretty(operation.arguments) }}</pre><pre>{{ pretty(operation.result) }}</pre></details>
                        <button v-if="['data_export', 'data_export_tsv'].includes(operation.name) && operation.status === 'complete'" type="button" @click="download(operation.id, operation.name)">下载文件</button>
                    </template>
                </article>
            </div>
            <details><summary>附件（上传后可用于本页或机器人对话）</summary>
                <label for="assistant-file">选择附件（最大 5 MiB，保留 24 小时）<input id="assistant-file" type="file" :disabled="busy" @change="upload" /></label>
                <ul><li v-for="file in files" :key="file.id">{{ file.name }} · 附件编号：<code>{{ file.id }}</code> <button type="button" @click="useFile(file)">插入指令</button><button type="button" @click="removeFile(file.id)">删除附件</button></li></ul>
            </details>
            <form class="composer" @submit.prevent="send">
                <p>可说“记住：以后默认使用人民币”保存偏好，“查看偏好”核对，“清除偏好”删除。</p><label for="assistant-input">你的指令</label><textarea id="assistant-input" v-model="input" rows="3" maxlength="6000" placeholder="请输入要查询或执行的操作" :disabled="busy" />
                <button type="submit" :disabled="busy || !input.trim() || !status?.enabled">{{ busy ? '发送中…' : '发送' }}</button>
                <p v-if="pending">对话草稿保留 7 天。可以先问别的问题，稍后补充或说“取消”。</p>
            </form>
        </template>

        <template v-else-if="tab === 'bindings'">
            <h2>绑定机器人</h2><p>在机器人私聊发送绑定码。绑定码十分钟内有效，只能使用一次。两端均使用当前登录用户的权限。</p>
            <div class="toolbar"><button type="button" :disabled="!status?.feishuEnabled || busy" @click="bind('feishu')">生成飞书绑定码</button><button type="button" :disabled="!status?.wecomEnabled || busy" @click="bind('wecom')">生成企微绑定码</button></div>
            <pre v-if="bindingCode" class="binding-code">{{ bindingCode }}</pre>
            <ul><li v-for="binding in status?.bindings || []" :key="binding.id">{{ binding.channel === 'feishu' ? '飞书' : '企微' }} · {{ binding.sender }} · {{ binding.timezone }} <button type="button" @click="unbind(binding.id)">解绑</button></li></ul>
            <p>企微长连接和飞书均支持在私聊中接收票据图片和账单文件。请核对预览，直接说明更正内容或回复“确认导入”。导出的 CSV 或 TSV 会发回当前私聊。涉及密码和双因素认证的操作请在网页完成。</p>
        </template>

        <template v-else-if="tab === 'records'">
            <button type="button" @click="refresh">刷新执行记录</button>
            <article v-for="entry in tasks" :key="entry.task.id" class="turn"><strong>{{ entry.task.channel }} · {{ stateLabel(entry.task.status) }}</strong><p>{{ entry.task.input }}</p><p class="assistant-message">{{ entry.task.output }}</p>
                <p v-if="entry.draft">待补充的请求 · {{ entry.draft }}</p>
                <p v-if="entry.task.replyState" class="task-state">
                    企微回复 · {{ deliveryLabel(entry.task.replyState) }} {{ entry.task.replyAt ? localTime(entry.task.replyAt / 1000) : entry.task.replyError }}
                    <button v-if="status?.admin && entry.task.replyState === 'failed'" type="button" :disabled="busy" @click="resend(entry.task.id)">仅补发结果</button>
                </p>
                <div v-for="operation in entry.operations" :key="operation.id"><details><summary>{{ operation.description || operation.name }} · {{ stateLabel(operation.status) }} · 技术详情</summary><pre>{{ pretty(operation.arguments) }}</pre><pre>{{ pretty(operation.result) }}</pre></details><div v-if="operation.status === 'waiting'"><button type="button" :disabled="busy" @click="confirm(operation.id, true)">确认执行</button><button type="button" :disabled="busy" @click="confirm(operation.id, false)">取消</button></div><button v-if="['data_export', 'data_export_tsv'].includes(operation.name) && operation.status === 'complete'" type="button" @click="download(operation.id, operation.name)">下载文件</button></div>
            </article>
        </template>

        <form v-else-if="tab === 'settings' && config" class="configuration" @submit.prevent="save">
            <h2>模型连接</h2>
            <label class="check"><input type="checkbox" v-model="config.enabled" /> 启用 AI 助手</label>
            <label>OpenAI 兼容 Base URL<input v-model.trim="config.baseUrl" type="url" placeholder="https://api.example.com/v1" /></label>
            <label>API Key<input v-model="config.apiKey" type="password" autocomplete="new-password" /></label>
            <label>Model<input v-model.trim="config.model" placeholder="支持工具调用的模型名称" /></label>
            <label>视觉模型（选填）<input v-model.trim="config.visionModel" placeholder="默认使用上面的模型，复用同一服务" /></label>
            <p>测试连接会用样图检查识图能力。收到票据或账单后会先展示预览，回复“确认导入”再入账。</p>
            <div class="columns"><label>请求超时（秒）<input v-model.number="config.timeout" type="number" min="5" max="90" required /></label><label>每轮工具步数<input v-model.number="config.maxSteps" type="number" min="1" max="24" required /></label><label>每用户每日任务数<input v-model.number="config.dailyLimit" type="number" min="1" max="10000" required /></label></div>
            <label class="check"><input type="checkbox" v-model="config.allowPrivateUrl" /> 允许本地／私有网络模型地址及 HTTP</label>
            <label class="check"><input type="checkbox" v-model="config.adminDirectWrite" /> 管理员直接执行明确的操作，包括删除和批量修改。附件导入仍需确认。</label>
            <label class="check"><input type="checkbox" v-model="config.autoCreate" /> 其他情况下自动执行新增操作</label>
            <h2>飞书自建应用机器人</h2>
            <label class="check"><input type="checkbox" v-model="config.feishuEnabled" /> 启用飞书</label>
            <label>App ID<input v-model.trim="config.feishuAppId" /></label><label>App Secret<input v-model="config.feishuAppSecret" type="password" autocomplete="new-password" /></label><label>Verification Token<input v-model="config.feishuVerifyToken" type="password" autocomplete="new-password" /></label><label>Encrypt Key<input v-model="config.feishuEncryptKey" type="password" autocomplete="new-password" /></label>
            <p>请订阅 im.message.receive_v1 事件，开通私聊消息接收、发送和图片及文件资源读写权限。回调地址如下。</p><code>{{ origin }}/integrations/feishu/events</code>
            <h2>企业微信智能机器人（长连接 API）</h2>
            <label class="check"><input type="checkbox" v-model="config.wecomEnabled" /> 启用企微智能机器人</label>
            <label>BotID<input v-model.trim="config.wecomBotId" placeholder="企微机器人配置页的 BotID" /></label><label>长连接 Secret<input v-model="config.wecomBotSecret" type="password" autocomplete="new-password" placeholder="企微 API 模式专用 Secret" /></label>
            <p>请在企微智能机器人设置中选择“API 配置 → 使用长连接”，保存后复制 BotID 和长连接 Secret 到这里。服务器会自动建立连接、发送心跳并在断线后重连，无需填写域名、URL、Token 或 EncodingAESKey。切换模式或更换凭据后，请重新生成企微绑定码并在私聊发送。</p>
            <div v-if="status?.wecomConnection" class="notice">
                <strong>{{ status.wecomConnection.message }}</strong>
                <template v-if="status.wecomStats">
                    <p>今日（北京时间）收到 {{ status.wecomStats.received }} 条，企微已接收回复 {{ status.wecomStats.sent }} 条。</p>
                    <p>正在处理 {{ status.wecomStats.processing }} · 待发送或确认 {{ status.wecomStats.pending }} · 发送失败 {{ status.wecomStats.failed }}</p>
                    <p>最近心跳 {{ localTime(status.wecomConnection.heartbeat) }} · 最近收到 {{ localTime(status.wecomConnection.lastReceived) }} · 最近回执 {{ localTime(status.wecomConnection.lastReply) }}</p>
                    <p v-if="status.wecomConnection.lastError">最近断线 {{ localTime(status.wecomConnection.disconnected) }} · {{ status.wecomConnection.lastError }} · 重连 {{ status.wecomConnection.reconnects }} 次</p>
                    <button type="button" @click="tab = 'records'">查看执行记录与补发结果</button>
                </template>
            </div>
            <div class="toolbar"><button type="submit" :disabled="busy">保存配置</button><button type="button" :disabled="busy" @click="testModel">测试已保存的模型</button></div>
            <p>密钥仅保存于后端，星号表示保持现有值；清空后保存表示删除。连接测试会产生少量模型用量，不操作账本。</p>
        </form>
        <p v-if="status && !status.admin" class="admin-help">当前用户 ID：{{ status.uid }}。实例管理员由部署配置 EBK_ASSISTANT_ADMIN_UIDS 指定。</p>
    </section>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount } from 'vue';
import services from '@/lib/services.ts';

interface Attachment { id: string; name: string; expires: number }
interface Binding { id: string; channel: string; sender: string; timezone: string }
interface Status { enabled: boolean; admin: boolean; adminDirectWrite: boolean; uid: string; bindings: Binding[]; feishuEnabled: boolean; wecomEnabled: boolean; wecomConnection?: { state: string; message: string; updated: number; heartbeat: number; lastReceived: number; lastReply: number; lastError: string; disconnected: number; reconnects: number }; wecomStats?: { received: number; sent: number; pending: number; failed: number; processing: number } }
interface Configuration { enabled: boolean; baseUrl: string; apiKey: string; model: string; visionModel: string; timeout: number; maxSteps: number; dailyLimit: number; autoCreate: boolean; adminDirectWrite: boolean; allowPrivateUrl: boolean; feishuEnabled: boolean; feishuAppId: string; feishuAppSecret: string; feishuVerifyToken: string; feishuEncryptKey: string; wecomEnabled: boolean; wecomMode: string; wecomBotId: string; wecomBotSecret: string; wecomToken: string; wecomAesKey: string }
interface Operation { id: string; name: string; description: string; arguments: string; result: string; status: string }
interface TaskEntry { draft?: string; task: { replyState?: string; replyAt?: number; replyError?: string; id: string; session: string; channel: string; input: string; output: string; status: string }; operations: Operation[] }
const tab = ref('chat'); const status = ref<Status>(); const config = ref<Configuration>(); const tasks = ref<TaskEntry[]>([]);
const files = ref<Attachment[]>([]);
const input = ref(''); const error = ref(''); const notice = ref(''); const bindingCode = ref(''); const busy = ref(false); const loading = ref(false);
const session = ref(crypto.randomUUID()); const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai'; const origin = window.location.origin;
let timer: ReturnType<typeof setInterval> | undefined;
const tabs = computed(() => [{key:'chat',name:'对话'},{key:'bindings',name:'机器人绑定'},{key:'records',name:'执行记录'},...(status.value?.admin ? [{key:'settings',name:'模型与渠道'}] : [])]);
const conversation = computed(() => tasks.value.filter(item => item.task.session === session.value).slice().reverse());
const pending = computed(() => conversation.value.some(item => ['pending','running','waiting','blocked','queued'].includes(item.task.status)));
function stateLabel(state: string): string { return ({expired:'草稿已过期',pending:'等待处理',running:'执行中',waiting:'等待确认',blocked:'等待你的回复',queued:'补充已收到',superseded:'已由新方案替代',approved:'已确认',complete:'已完成',failed:'失败',uncertain:'结果待核对',cancelled:'已取消'} as Record<string,string>)[state] || state; }
function localTime(seconds: number): string { return seconds ? new Date(seconds * 1000).toLocaleString() : '暂无'; }
function deliveryLabel(state: string): string { return ({reconnect:'重连后补发',queued:'等待回执',sent:'企微已接收',retry:'等待重试',push:'等待私聊补发',failed:'发送失败',expired:'已过期'} as Record<string,string>)[state] || state; }
async function resend(id: string): Promise<void> {
    busy.value = true;
    try { await services.assistantPost('resend', { id }); notice.value = '已安排补发结果，账务操作不会重复执行。'; await refresh(); }
    catch (e) { showError(e); } finally { busy.value = false; }
}
function pretty(value: string): string { if (!value) return ''; try { return JSON.stringify(JSON.parse(value), null, 2); } catch { return value; } }
function showError(value: unknown): void { const item = value as { response?: { data?: { message?: string } }; message?: string }; error.value = item?.response?.data?.message || item?.message || '操作失败，请重试。'; }
async function refresh(): Promise<void> { if (loading.value) return; loading.value = true; try { const response = await services.assistantGet<TaskEntry[]>('tasks'); tasks.value = response.data.result || []; } catch (e) { showError(e); } finally { loading.value = false; } }
async function loadStatus(): Promise<void> { status.value = (await services.assistantGet<Status>('status')).data.result; }
async function send(): Promise<void> { busy.value = true; error.value = ''; try { await services.assistantPost('messages',{message:input.value,session:session.value,requestId:crypto.randomUUID(),timezone}); input.value = ''; await refresh(); } catch(e) { showError(e); } finally { busy.value = false; } }
function newSession(): void { session.value = crypto.randomUUID(); notice.value = ''; }
async function confirm(id: string, accept: boolean): Promise<void> { busy.value = true; try { await services.assistantPost('confirm',{id,accept}); await refresh(); } catch(e) { showError(e); } finally { busy.value = false; } }
async function bind(channel: string): Promise<void> { busy.value = true; try { bindingCode.value = (await services.assistantPost<{code:string}>('binding',{channel,timezone})).data.result.code; } catch(e) { showError(e); } finally { busy.value = false; } }
async function unbind(id: string): Promise<void> { try { await services.assistantPost('unbind',{id}); await loadStatus(); } catch(e) { showError(e); } }
async function save(): Promise<void> { busy.value = true; error.value = ''; try { if (config.value) config.value.wecomMode = 'websocket'; config.value = (await services.assistantPost<Configuration>('settings',config.value)).data.result; await loadStatus(); notice.value = '配置已保存，对新请求生效。'; } catch(e) { showError(e); } finally { busy.value = false; } }
async function testModel(): Promise<void> { busy.value = true; error.value = ''; try { notice.value = (await services.assistantPost<{message:string}>('test',{})).data.result.message; } catch(e) { showError(e); } finally { busy.value = false; } }
async function download(id: string, action: string): Promise<void> { try { const response = await services.assistantDownload(id); const url = URL.createObjectURL(response.data); const a = document.createElement('a'); a.href = url; a.download = action === 'data_export_tsv' ? 'transactions.tsv' : 'transactions.csv'; a.click(); setTimeout(() => URL.revokeObjectURL(url), 1000); } catch(e) { showError(e); } }
async function loadFiles(): Promise<void> { files.value = (await services.assistantGet<Attachment[]>('attachments')).data.result || []; }
function useFile(file: Attachment): void { input.value += `\n附件 ${file.name}，fileId=${file.id}。`; }
async function upload(event: Event): Promise<void> { const target = event.target as HTMLInputElement; const file = target.files?.[0]; if (!file) return; busy.value = true; error.value = ''; try { const data = new FormData(); data.append('file', file); const result = (await services.assistantPost<Attachment>('attachments', data)).data.result; await loadFiles(); useFile(result); notice.value = '附件已上传，可在指令中说明如何处理；也可复制附件编号给机器人。'; } catch(e) { showError(e); } finally { target.value = ''; busy.value = false; } }
async function removeFile(id: string): Promise<void> { try { await services.assistantPost('attachments/delete', {id}); await loadFiles(); } catch(e) { showError(e); } }
onMounted(async () => { try { await loadStatus(); await loadFiles(); if(status.value?.admin) config.value = (await services.assistantGet<Configuration>('settings')).data.result; await refresh(); timer = setInterval(() => { if (!document.hidden) { void refresh(); void loadStatus().catch(showError); } }, 2500); } catch(e) { showError(e); } });
onBeforeUnmount(() => { if(timer) clearInterval(timer); });
</script>

<style scoped>
.assistant-panel{max-width:1000px;margin:auto;padding:1.5rem;color:inherit}h1{font-size:1.7rem;margin-bottom:.5rem}h2{font-size:1.15rem;margin-top:1.3rem}p{margin:.65rem 0}nav,.toolbar{display:flex;flex-wrap:wrap;gap:.65rem;margin:1rem 0}button{border:1px solid #8886;border-radius:8px;padding:.6rem 1rem;cursor:pointer;background:transparent;color:inherit;min-height:44px}button:hover,button[aria-pressed=true]{background:#c67e4820;border-color:#c67e48}button:disabled{opacity:.5;cursor:default}input,textarea{width:100%;border:1px solid #8887;border-radius:8px;padding:.7rem;background:transparent;color:inherit;box-sizing:border-box;font:inherit}input:focus,textarea:focus,button:focus-visible{outline:2px solid #c67e48;outline-offset:2px}label{display:grid;gap:.4rem;margin:.75rem 0}.check{display:flex;align-items:center;gap:.65rem}.check input{width:auto}.columns{display:grid;grid-template-columns:repeat(3,1fr);gap:1rem}.notice{padding:.75rem;border-radius:8px;background:#c67e4818}.error{background:#d32f2f15;color:#d32f2f}.turn{border:1px solid #8884;border-radius:10px;padding:1rem;margin:1rem 0}.user-message{font-weight:600}.assistant-message,.user-message{white-space:pre-wrap;overflow-wrap:anywhere}.task-state{font-size:.85rem;opacity:.7}.confirmation{padding:1rem;background:#c67e4814;border-radius:8px}.confirmation button{margin-right:.5rem}pre{white-space:pre-wrap;overflow-wrap:anywhere;font-size:.85rem;max-height:24rem;overflow:auto}summary{cursor:pointer;padding:.6rem 0}.composer{border-top:1px solid #8884;padding-top:.7rem}.empty{padding:2rem 0;opacity:.65}.admin-help{font-size:.8rem;opacity:.7;margin-top:2rem}code{overflow-wrap:anywhere}.binding-code{padding:1rem;background:#8881}@media(max-width:600px){.assistant-panel{padding:1rem}.columns{grid-template-columns:1fr}nav button{flex:1}}
</style>
