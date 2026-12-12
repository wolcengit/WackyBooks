<script setup>
import { useAppContext } from '../context.js';
import { dateLabel } from '../format.js';

const {
  session: { busy },
  system: { tasks, taskPage, taskPages, loadTasks, taskStatus, pageSizeInput, settingsMessage, settingsError, saveSystemSettings, ldapForm, ldapMessage, ldapError, ldapTestUsername, ldapTestPassword, ldapAction, oidcForm, oidcMessage, oidcError, oidcAction },
} = useAppContext();
</script>

<template>
  <main class="content">
    <div class="page-heading"><h1>后台管理</h1></div>
    <section aria-labelledby="tasks-heading">
      <div class="section-heading"><h2 id="tasks-heading">后台任务</h2><button @click="loadTasks()">刷新</button></div>
      <div class="table-wrap"><table><thead><tr><th>任务</th><th>书库</th><th>状态</th><th>提交时间</th><th>详情</th></tr></thead><tbody>
        <tr v-for="task in tasks" :key="task.ID">
          <td>{{ task.Type }}</td><td>{{ task.CurrentLibrary || task.Library || '—' }}</td>
          <td>{{ taskStatus(task.Status) }}</td><td>{{ dateLabel(task.Created) }}</td>
          <td>{{ task.Error || (task.CurrentBook ? '正在处理《' + task.CurrentBook + '》' : '') }}</td>
        </tr>
        <tr v-if="!tasks.length"><td colspan="5">暂无后台任务</td></tr>
      </tbody></table></div>
      <nav v-if="taskPages > 1" class="shelf-pagination">
        <button :disabled="taskPage === 1" @click="loadTasks(taskPage - 1)">上一页</button>
        {{ taskPage }} / {{ taskPages }}
        <button :disabled="taskPage === taskPages" @click="loadTasks(taskPage + 1)">下一页</button>
      </nav>
    </section>
    <details class="ldap-panel" aria-labelledby="system-settings-heading">
      <summary id="system-settings-heading">系统参数</summary>
      <form class="form" @submit.prevent="saveSystemSettings">
        <label>封面列表每页书籍数
          <input v-model.number="pageSizeInput" type="number" min="1" max="100" step="1" required>
        </label>
        <button class="primary" :disabled="busy">保存系统参数</button>
      </form>
      <p v-if="settingsError" class="error ldap-result" role="alert">{{ settingsError }}</p>
      <p v-if="settingsMessage" class="ldap-result" role="status">{{ settingsMessage }}</p>
    </details>
    <details class="ldap-panel" aria-labelledby="ldap-heading">
      <summary id="ldap-heading">LDAP 配置<span v-if="ldapForm" class="config-state" :class="{ enabled: ldapForm.Enabled }">{{ ldapForm.Enabled ? '已启用' : '未启用' }}</span></summary>
      <form v-if="ldapForm" class="ldap-form" @submit.prevent="ldapAction(false)">
        <label class="ldap-toggle ldap-wide"><input v-model="ldapForm.Enabled" type="checkbox">启用 LDAP 登录</label>
        <label>服务器地址<input v-model="ldapForm.URL" placeholder="ldaps://ldap.example.org:636" :required="ldapForm.Enabled"><small><code>ldaps://</code> 使用 TLS，<code>ldap://</code> 默认使用 StartTLS。</small></label>
        <label>用户搜索 Base DN<input v-model="ldapForm.BaseDN" placeholder="ou=people,dc=example,dc=org" :required="ldapForm.Enabled"></label>
        <label class="ldap-toggle ldap-wide"><input v-model="ldapForm.PlainLDAP" type="checkbox">明文 LDAP（仅用于 ldap://）</label>
        <p v-if="ldapForm.PlainLDAP" class="admin-hint ldap-wide">服务账号和用户的密码会在应用与 LDAP 服务器之间明文传输。</p>
        <label>绑定账号（DN 或 UPN）<input v-model="ldapForm.BindDN" placeholder="cn=reader,dc=example,dc=org"><small>目录允许匿名搜索时可留空。</small></label>
        <label>绑定密码<input v-model="ldapForm.BindPassword" type="password" autocomplete="new-password" :placeholder="ldapForm.HasBindPassword ? '留空沿用已保存密码' : ''" :disabled="ldapForm.ClearBindPassword"></label>
        <label v-if="ldapForm.HasBindPassword" class="ldap-toggle ldap-wide"><input v-model="ldapForm.ClearBindPassword" type="checkbox">清除已保存的绑定密码</label>
        <label>用户过滤器<input v-model="ldapForm.UserFilter" :required="ldapForm.Enabled"><small>用 <code>{username}</code> 表示登录名。</small></label>
        <label>用户标识属性<input v-model="ldapForm.IDAttribute" :required="ldapForm.Enabled"><small>OpenLDAP 用 <code>entryUUID</code>，Active Directory 用 <code>objectGUID</code>。目录无法读取这些属性时可填 <code>dn</code>。</small></label>
        <label v-if="!ldapForm.PlainLDAP" class="ldap-wide">CA 证书（PEM，可选）<textarea v-model="ldapForm.CA" rows="3" placeholder="留空使用系统信任库"></textarea></label>
        <label>测试账号（可选）<input v-model="ldapTestUsername" maxlength="512"><small>同时填写测试密码可验证实际登录流程。</small></label>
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
        <label>管理员 Claim<input v-model="oidcForm.AdminClaim" placeholder="groups"></label>
        <label>管理员 Claim 值<input v-model="oidcForm.AdminValue" placeholder="wackybooks-admin"><small>两项同时填写后，匹配该 Claim 的用户可管理书库。</small></label>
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
