<template>
  <div class="card">
    <h2 class="card-title">如何安全获取 Session 凭证</h2>
    <p class="card-sub">
      全程无需提供账号密码，无需安装任何第三方浏览器插件（杜绝全站 Cookie 泄露风险），临时凭证充值完成瞬间自动覆写销毁。
    </p>

    <div style="display: flex; flex-direction: column; gap: 14px">
      <div class="step-box" style="background: var(--bg-input); border-radius: 12px; padding: 14px 16px">
        <strong style="color: var(--primary)">第一步：登录 ChatGPT 官网</strong>
        <div style="margin-top: 4px; color: var(--text)">
          在浏览器打开 <code class="mono">https://chatgpt.com/</code> 并登录您需要充值的 ChatGPT 账号。
        </div>
      </div>

      <div class="step-box" style="background: var(--bg-input); border-radius: 12px; padding: 14px 16px">
        <strong style="color: var(--primary)">第二步：打开 Session 会话链接</strong>
        <div style="margin-top: 4px; color: var(--text)">
          在同一浏览器的地址栏输入并访问：<code class="mono">https://chatgpt.com/api/auth/session</code>，页面会显示一段以 <code class="mono">{</code> 开头、<code class="mono">}</code> 结尾的 JSON 文本。
        </div>
      </div>

      <div class="step-box" style="background: var(--bg-input); border-radius: 12px; padding: 14px 16px">
        <strong style="color: var(--primary)">第三步：全选复制并核对充值</strong>
        <div style="margin-top: 4px; color: var(--text)">
          按 <code class="mono">Ctrl + A</code> 全选并 <code class="mono">Ctrl + C</code> 复制整段文本（手机长按选择「全选 → 复制」），回到本站「卡密兑换」第 2 步粘贴并勾选确认邮箱/手机号无误即可。
        </div>
      </div>

      <div class="alert alert-info" style="margin-bottom: 0">
        <strong>安全说明：</strong>本站已在充值完成瞬间通过 AES-256-GCM 内存覆写销毁您的临时会话凭证，并在开通瞬间自动关停下期自动续费，次月绝不乱扣费。
      </div>
    </div>

    <div style="margin-top: 20px">
      <router-link to="/" class="btn btn-primary">返回卡密兑换</router-link>
    </div>
  </div>
</template>
