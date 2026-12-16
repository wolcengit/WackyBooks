<script setup>
import { useAppContext } from '../context.js';
import { dateLabel } from '../format.js';
import AISettings from '../components/AISettings.vue';

const {
  session: { busy },
  system: { tasks, taskPage, taskPages, loadTasks, taskStatus, cancelScan, pageSizes, resetPageSizes, settingsMessage, settingsError, saveSystemSettings, ldapForm, ldapMessage, ldapError, ldapTestUsername, ldapTestPassword, ldapAction, oidcForm, oidcMessage, oidcError, oidcAction },
} = useAppContext();

const sizeGroups = [
  ['书架与阅读', [
    ['Home', '首页最近阅读、最近新增各显示'],
    ['BooksPerPage', '封面列表每页书籍数', '含书库、分类下的书籍、收藏和标签内容'],
    ['Groups', '顶部分类每页项数', '适用于出版社、作者、系列和标签'],
    ['Search', '超级搜索每次加载条数'],
    ['CSV', 'CSV 预览每页数据行数'],
  ]],
  ['音频与视频', [
    ['AudioHome', '继续收听、最近更新各显示'],
    ['Audio', '音频列表每页项数', '含音乐、有声书、分类和播放队列'],
    ['Video', '视频每页项数'],
  ]],
  ['后台管理', [
    ['Libraries', '书库列表每页项数'],
    ['LibraryGroups', '书目管理每页项数', '含书名、出版社、作者、系列和标签'],
    ['AI', 'AI 书目治理每页记录数'],
    ['Users', '用户管理每页人数'],
    ['Tasks', '后台任务每页记录数'],
  ]],
];

function scanDetail(task) {
  if (task.Error) return task.Error;
  if (task.Type === '书库可用性检查') {
    if (task.Status === 'completed') return `已清理 ${task.RemovedBooks} 条书目、${task.RemovedDirectories} 个目录、${task.RemovedTracks} 条音轨`;
    if (task.Status === 'committing') return '正在提交检查结果';
    if (task.Status === 'running') return task.CurrentBook ? '正在检查 ' + task.CurrentBook : '正在准备检查';
    return '';
  }
  if (task.Status === 'committing') return '正在提交扫描结果';
  if (task.Status !== 'running') return '';
  if (!task.FilesCounted) return '正在统计文件';
  if (task.CurrentBook) return '正在处理《' + task.CurrentBook + '》';
  return task.FileIndex < task.FileTotal ? '正在准备扫描' : '正在更新索引';
}

function changeLDAPPort() {
  const form = ldapForm.value;
  if (form.Port === 389 || form.Port === 636) form.Port = form.SecurityProtocol === 'ldaps' ? 636 : 389;
}
</script>

<template>
  <main class="content">
    <div class="page-heading"><h1>后台管理</h1></div>
    <section aria-labelledby="tasks-heading">
      <div class="section-heading"><h2 id="tasks-heading">后台任务</h2><div class="actions"><a class="button" href="#admin-ai/jobs">AI 分析任务</a><button @click="loadTasks()">刷新</button></div></div>
      <div class="table-wrap"><table class="responsive-list scan-tasks"><thead><tr><th>任务</th><th>书库</th><th>状态</th><th>提交时间</th><th>详情</th><th>操作</th></tr></thead><tbody>
        <tr v-for="task in tasks" :key="task.ID">
          <td>{{ task.Type }}</td><td>{{ task.CurrentLibrary || task.Library || '—' }}</td>
          <td>{{ taskStatus(task.Status) }}</td><td>{{ dateLabel(task.Created) }}</td>
          <td><span v-if="task.FilesCounted" class="scan-count">({{ task.FileIndex }}/{{ task.FileTotal }})</span> {{ scanDetail(task) }}</td>
          <td><button v-if="task.Status === 'queued' || task.Status === 'running'" class="danger" :disabled="busy" @click="cancelScan(task)">取消</button></td>
        </tr>
        <tr v-if="!tasks.length"><td colspan="6">暂无后台任务</td></tr>
      </tbody></table></div>
      <nav v-if="taskPages > 1" class="shelf-pagination">
        <button :disabled="taskPage === 1" @click="loadTasks(taskPage - 1)">上一页</button>
        {{ taskPage }} / {{ taskPages }}
        <button :disabled="taskPage === taskPages" @click="loadTasks(taskPage + 1)">下一页</button>
      </nav>
    </section>
    <details class="ldap-panel" aria-labelledby="system-settings-heading">
      <summary id="system-settings-heading">系统参数</summary>
      <form v-if="pageSizes" class="display-settings" @submit.prevent="saveSystemSettings" @input="settingsMessage = ''; settingsError = ''">
        <p>显示数量适用于所有用户。请输入 1 到 100 之间的整数。</p>
        <div class="size-groups">
          <fieldset v-for="[title, fields] in sizeGroups" :key="title" :disabled="busy">
            <legend>{{ title }}</legend>
            <label v-for="[key, label, hint] in fields" :key="key">
              <span>{{ label }}<small v-if="hint" :id="'hint-' + key">{{ hint }}</small></span>
              <input v-model.number="pageSizes[key]" :name="key" :aria-label="label" :aria-describedby="hint ? 'hint-' + key : undefined"
                type="number" min="1" max="100" step="1" required>
            </label>
          </fieldset>
        </div>
        <div class="actions">
          <button class="primary" :disabled="busy">保存系统参数</button>
          <button type="button" :disabled="busy" @click="resetPageSizes">恢复默认值</button>
        </div>
      </form>
      <p v-else-if="!settingsError" role="status">正在加载系统参数…</p>
      <p v-if="settingsError" class="error ldap-result" role="alert">{{ settingsError }}</p>
      <p v-if="settingsMessage" class="ldap-result" role="status">{{ settingsMessage }}</p>
    </details>
    <AISettings />
    <details class="ldap-panel" aria-labelledby="ldap-heading">
      <summary id="ldap-heading">LDAP 配置<span v-if="ldapForm" class="config-state" :class="{ enabled: ldapForm.Enabled }">{{ ldapForm.Enabled ? '已启用' : '未启用' }}</span></summary>
      <form v-if="ldapForm" class="ldap-form" @submit.prevent="ldapAction(false)">
        <label class="ldap-toggle ldap-wide"><input v-model="ldapForm.Enabled" type="checkbox">启用 LDAP 登录</label>
        <label>认证方式
          <select v-model="ldapForm.Mode">
            <option value="bind_dn">LDAP（绑定 DN）</option>
            <option value="direct">LDAP（直接绑定）</option>
          </select>
        </label>
        <label>安全协议
          <select v-model="ldapForm.SecurityProtocol" @change="changeLDAPPort">
            <option value="starttls">StartTLS</option>
            <option value="ldaps">LDAPS</option>
            <option value="unencrypted">明文 LDAP</option>
          </select>
        </label>
        <label>主机<input v-model="ldapForm.Host" placeholder="ldap.example.org" :required="ldapForm.Enabled"><small>主机名或 IP，多台主机用逗号分隔。</small></label>
        <label>端口<input v-model.number="ldapForm.Port" type="number" min="1" max="65535" required></label>
        <p v-if="ldapForm.SecurityProtocol === 'unencrypted'" class="admin-hint ldap-wide">明文连接会在网络上传输未加密的密码。</p>
        <label v-else class="ldap-wide">CA 证书（PEM，可选）<textarea v-model="ldapForm.CA" rows="3" placeholder="留空使用系统信任库"></textarea></label>
        <template v-if="ldapForm.Mode === 'bind_dn'">
          <label>绑定 DN 或 UPN<input v-model="ldapForm.BindDN" placeholder="cn=service,dc=example,dc=org"><small>匿名搜索时，绑定账号和密码均留空。</small></label>
          <label>绑定密码<input v-model="ldapForm.BindPassword" type="password" autocomplete="new-password" :placeholder="ldapForm.HasBindPassword ? '连接设置和账号不变时留空沿用' : ''" :disabled="ldapForm.ClearBindPassword"></label>
          <label v-if="ldapForm.HasBindPassword" class="ldap-toggle ldap-wide"><input v-model="ldapForm.ClearBindPassword" type="checkbox">清除已保存的绑定密码</label>
          <label class="ldap-toggle ldap-wide"><input v-model="ldapForm.AttributesInBind" type="checkbox">以搜索账号读取用户属性和组信息</label>
        </template>
        <label v-else class="ldap-wide">用户 DN 模板<input v-model="ldapForm.UserDN" placeholder="uid=%s,ou=people,dc=example,dc=org" :required="ldapForm.Enabled"><small>%s 代表登录名。保存直接绑定配置会清除服务账号和密码。</small></label>
        <label>用户搜索基准 DN{{ ldapForm.Mode === 'direct' ? '（可选）' : '' }}<input v-model="ldapForm.UserBase" placeholder="ou=people,dc=example,dc=org" :required="ldapForm.Enabled && ldapForm.Mode === 'bind_dn'"><small v-if="ldapForm.Mode === 'direct'">模板是完整 DN 时可留空，使用 UPN 时必填。</small></label>
        <label>用户过滤器<input v-model="ldapForm.Filter" placeholder="(uid=%s)" :required="ldapForm.Enabled"><small>%s 为完整登录名，%u 为 @ 前的用户名，%d 为域名。</small></label>
        <label>用户标识属性<input v-model="ldapForm.IDAttribute" :required="ldapForm.Enabled"><small>可用 dn、entryUUID 或 objectGUID。修改可能生成新的读者身份。</small></label>
        <label>超时（秒）<input v-model.number="ldapForm.TimeoutSeconds" type="number" min="1" max="60" required></label>
        <label>允许登录域（可选）<input v-model="ldapForm.Domain" placeholder="example.org"><small>留空时可使用短用户名。</small></label>
        <label class="ldap-toggle ldap-wide"><input v-model="ldapForm.GroupsEnabled" type="checkbox">仅允许指定组的成员登录</label>
        <template v-if="ldapForm.GroupsEnabled">
          <label>组搜索基准 DN<input v-model="ldapForm.GroupDN" placeholder="ou=groups,dc=example,dc=org" :required="ldapForm.Enabled"></label>
          <label>组过滤器<input v-model="ldapForm.GroupFilter" placeholder="(cn=readers)"><small>留空时匹配搜索范围内的任意组。</small></label>
          <label>组成员属性<input v-model="ldapForm.GroupMemberUID" placeholder="member" :required="ldapForm.Enabled"></label>
          <label>用户成员标识<input v-model="ldapForm.UserUID" placeholder="dn" :required="ldapForm.Enabled"></label>
        </template>
        <label>测试账号（可选）<input v-model="ldapTestUsername" placeholder="reader" maxlength="512" autocomplete="off"></label>
        <label>测试密码<input v-model="ldapTestPassword" type="password" autocomplete="off" maxlength="4096"></label>
        <div class="actions ldap-wide">
          <button type="button" :disabled="busy" @click="ldapAction(true)">{{ ldapTestUsername || ldapTestPassword ? '测试登录' : '测试连接' }}</button>
          <button class="primary" :disabled="busy">保存 LDAP 配置</button>
        </div>
      </form>
      <p v-if="ldapError" class="error ldap-result" role="alert">{{ ldapError }}</p>
      <p v-if="ldapMessage" class="ldap-result" role="status">{{ ldapMessage }}</p>
    </details>
    <details class="ldap-panel" aria-labelledby="oidc-heading">
      <summary id="oidc-heading">OIDC / SSO 配置<span v-if="oidcForm" class="config-state" :class="{ enabled: oidcForm.Enabled }">{{ oidcForm.Enabled ? '已启用' : '未启用' }}</span></summary>
      <form v-if="oidcForm" class="ldap-form" @submit.prevent="oidcAction(false)">
        <label class="ldap-toggle ldap-wide"><input v-model="oidcForm.Enabled" type="checkbox">启用 OIDC 单点登录</label>
        <label>Issuer<input v-model="oidcForm.Issuer" type="url" placeholder="https://sso.example.org" :required="oidcForm.Enabled"><small>填写身份提供方的 issuer 地址，例如 Casdoor 的服务地址。</small></label>
        <label>回调地址<input v-model="oidcForm.RedirectURL" type="url" placeholder="https://books.example.org/api/oidc/callback" :required="oidcForm.Enabled"></label>
        <label>Client ID<input v-model="oidcForm.ClientID" autocomplete="off" :required="oidcForm.Enabled"></label>
        <label>Client Secret<input v-model="oidcForm.ClientSecret" type="password" autocomplete="new-password" :placeholder="oidcForm.HasClientSecret ? '留空沿用已保存密钥' : ''" :required="oidcForm.Enabled && !oidcForm.HasClientSecret"></label>
        <label class="ldap-wide">Scopes<input v-model="oidcForm.Scopes" placeholder="openid profile email"><small>以空格分隔；openid 会自动添加。</small></label>
        <div class="actions ldap-wide">
          <button type="button" :disabled="busy" @click="oidcAction(true)">测试发现文档</button>
          <button class="primary" :disabled="busy">保存 OIDC 配置</button>
        </div>
      </form>
      <p v-if="oidcError" class="error ldap-result" role="alert">{{ oidcError }}</p>
      <p v-if="oidcMessage" class="ldap-result" role="status">{{ oidcMessage }}</p>
    </details>
  </main>
</template>

<style scoped>
.display-settings { display: grid; gap: 1.15rem; }
.display-settings p, .display-settings small { color: var(--muted); font-size: .85rem; }
.size-groups { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 19rem), 1fr)); gap: 1.6rem; }
.size-groups fieldset { min-width: 0; border: 0; padding: 0; margin: 0; }
.size-groups legend { padding: 0; margin-bottom: .3rem; font-size: 1rem; font-weight: 650; }
.size-groups label { display: flex; align-items: center; justify-content: space-between; gap: .65rem; border-top: 1px solid var(--line); padding: .65rem 0; font-size: .92rem; }
.size-groups small { display: block; margin-top: .15rem; font-size: .8rem; }
.size-groups input { flex: none; width: 5rem; min-width: 0; text-align: center; font-variant-numeric: tabular-nums; }
</style>
