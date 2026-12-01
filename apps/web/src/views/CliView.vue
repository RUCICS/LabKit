<script setup lang="ts">
import { ref } from 'vue';

/** The install scripts download from the server that serves them. */
const origin = window.location.origin;
const unixInstall = `curl -fsSL ${origin}/api/cli/install.sh | sh`;
const windowsInstall = `irm ${origin}/api/cli/install.ps1 | iex`;
const authCommand = `labkit --server-url ${origin} auth`;

const copied = ref<string | null>(null);
let resetTimer: number | null = null;

async function copy(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    copied.value = text;
  } catch {
    copied.value = null;
    return;
  }
  if (resetTimer !== null) window.clearTimeout(resetTimer);
  resetTimer = window.setTimeout(() => (copied.value = null), 1500);
}
</script>

<template>
  <div class="page cli" data-testid="cli-page">
    <header class="page-header">
      <div>
        <h1 class="page-header__title">命令行工具</h1>
        <p class="page-header__desc">
          可选。用 <span class="mono">labkit</span> 可以在终端里提交、查看结果和排行榜，和在网页上提交完全等价。
        </p>
      </div>
    </header>

    <section class="section">
      <h2 class="cli__heading">1. 安装</h2>
      <p class="cli__text">在终端里运行下面一行。它会下载适合你电脑的版本，校验后装到用户目录，并加入 <span class="mono">PATH</span>。</p>

      <div class="cli__block">
        <div class="cli__label">macOS、Linux、WSL</div>
        <div class="cli__command">
          <code data-testid="cli-unix-install">{{ unixInstall }}</code>
          <button type="button" class="button button--sm" @click="copy(unixInstall)">{{ copied === unixInstall ? '已复制' : '复制' }}</button>
        </div>
        <p class="cli__note">支持 bash、zsh、fish 及其他 POSIX shell，装到 <span class="mono">~/.labkit/bin</span>。装完请打开一个新的终端。</p>
      </div>

      <div class="cli__block">
        <div class="cli__label">Windows（PowerShell）</div>
        <div class="cli__command">
          <code data-testid="cli-windows-install">{{ windowsInstall }}</code>
          <button type="button" class="button button--sm" @click="copy(windowsInstall)">{{ copied === windowsInstall ? '已复制' : '复制' }}</button>
        </div>
        <p class="cli__note">装到 <span class="mono">%USERPROFILE%\.labkit\bin</span>。当前窗口立即可用，之后新开的 PowerShell 和 cmd 窗口也可以使用。</p>
      </div>
    </section>

    <section class="section">
      <h2 class="cli__heading">2. 绑定账号</h2>
      <p class="cli__text">第一次使用前，在实验材料包的文件夹里运行一次，按提示在浏览器里用学校账号登录：</p>
      <code class="cli__code">labkit auth</code>
      <p class="cli__text">材料包里已经写好了服务器地址。如果要在材料包以外的目录绑定，请写上地址：</p>
      <div class="cli__command">
        <code data-testid="cli-auth">{{ authCommand }}</code>
        <button type="button" class="button button--sm" @click="copy(authCommand)">{{ copied === authCommand ? '已复制' : '复制' }}</button>
      </div>
    </section>

    <section class="section">
      <h2 class="cli__heading">3. 日常使用</h2>
      <p class="cli__text">在材料包的题目目录里，不用写题号，文件也会自动收集：</p>
      <code class="cli__code">labkit submit</code>
      <code class="cli__code">labkit history</code>
      <code class="cli__code">labkit board</code>
      <p class="cli__text">在其他目录里，在命令后面写上题号，例如 <span class="mono">labkit submit w1</span>。</p>
    </section>

    <section class="section">
      <h2 class="cli__heading">更新</h2>
      <p class="cli__text">再运行一次上面的安装命令即可，会换成服务器上的最新版本。</p>
    </section>
  </div>
</template>

<style scoped>
.cli {
  max-width: 760px;
}

.cli__heading {
  margin: 0 0 8px;
  font-size: 16px;
  font-weight: 650;
}

.cli__text {
  margin: 0 0 10px;
  color: var(--text-2);
  font-size: 14px;
}

.cli__block {
  display: grid;
  gap: 6px;
  margin-bottom: 18px;
}

.cli__label {
  font-size: 13px;
  font-weight: 600;
}

.cli__command {
  display: flex;
  align-items: center;
  gap: 10px;
}

.cli__command code,
.cli__code {
  display: block;
  flex: 1;
  min-width: 0;
  padding: 10px 12px;
  border-radius: var(--radius-sm);
  background: var(--bg-muted);
  font-family: var(--font-mono);
  font-size: 13px;
  overflow-x: auto;
  white-space: nowrap;
}

.cli__code {
  margin-bottom: 6px;
}

.cli__note {
  margin: 0;
  color: var(--text-3);
  font-size: 12.5px;
}
</style>
