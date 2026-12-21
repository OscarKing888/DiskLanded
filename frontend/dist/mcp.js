"use strict";

// 独立于扫描状态。启停时以服务端返回的实际监听状态为准。
(() => {
  const dialog = $("mcpDialog"), open = $("mcpOpen"), state = $("mcpState");
  const toggle = $("mcpToggle"), url = $("mcpURL"), copy = $("mcpCopy");
  const feedback = $("mcpFeedback"), hint = feedback.textContent;
  const configure = $("mcpConfigure"), result = $("mcpInstallResult");
  let running = false, busy = false, installing = false, clients = [];

  function render(status) {
    if (running !== status.running) configure.checked = status.running;
    running = status.running;
    state.dataset.state = open.dataset.state = running ? "running" : status.error ? "error" : "off";
    open.textContent = running ? "MCP 运行中 · " + status.port : status.error ? "MCP 异常" : "MCP 已关闭";
    state.textContent = running ? "运行中 · 端口 " + status.port : status.error ? "服务异常" : "已关闭";
    toggle.textContent = running ? "停止服务" : status.error ? "重试" : "开启服务";
    toggle.classList.toggle("primary", !running);
    $("mcpError").hidden = !status.error;
    $("mcpError").textContent = status.error;
    if (url.value !== status.url) {
      url.value = status.url;
      feedback.textContent = hint;
      result.hidden = true;
    }
    copy.disabled = !running;
    configure.disabled = !running || installing;
    $("mcpInstallHint").textContent = running
      ? "安装到当前用户目录。勾选后同时写入服务地址，通用安装只写 Skill。"
      : "安装到当前用户的 Skill 目录。开启服务后，可同时配置 MCP。";
  }

  async function update(change = false) {
    if (busy || installing) return;
    busy = true;
    toggle.disabled = true;
    try {
      render(change ? await api().SetMCPEnabled(!running) : await api().MCPStatus());
    } catch (err) {
      render({ running: false, url: "", error: String(err) });
    } finally {
      if (dialog.open) await loadClients();
      toggle.disabled = busy = false;
    }
  }

  function report(text, error = false) {
    result.classList.toggle("mcpError", error);
    result.textContent = text;
    result.hidden = false;
  }

  function renderClients() {
    const rows = clients.map((client) => {
      const row = document.createElement("div"), name = document.createElement("span");
      const path = document.createElement("code"), button = document.createElement("button");
      row.className = "mcpClient";
      name.textContent = client.name;
      path.textContent = client.skillLabel;
      path.title = client.skillPath;
      const withConfig = configure.checked && !!client.configPath;
      const ready = client.installed && !client.updateAvailable && (!withConfig || client.configured);
      if (client.updateAvailable) button.textContent = "更新 Skill";
      else if (ready) button.textContent = withConfig ? "已配置" : "已安装";
      else button.textContent = client.installed ? "配置 MCP" : "一键安装";
      button.disabled = installing || ready;
      button.title = withConfig ? client.skillPath + "\n" + client.configPath : client.skillPath;
      button.setAttribute("aria-label", client.name + " " + button.textContent);
      button.onclick = () => install(client, withConfig);
      row.append(name, path, button);
      return row;
    });
    $("mcpClients").replaceChildren(...rows);
  }

  async function loadClients() {
    try {
      clients = await api().MCPSkillClients();
      renderClients();
    } catch (err) { report(String(err), true); }
  }

  async function install(client, withConfig) {
    if (installing || busy) return;
    installing = toggle.disabled = configure.disabled = true;
    renderClients();
    const action = client.updateAvailable ? "更新" : "安装";
    report("正在为 " + client.name + " " + action + " Skill…");
    try {
      await api().InstallMCPSkill(client.id, withConfig);
      report(client.name + " 已" + action + " Skill" + (withConfig ? " 并配置 MCP。请重新加载客户端。" : "。请重新加载客户端并检查 MCP 地址。"));
    } catch (err) {
      report(String(err), true);
    } finally {
      installing = toggle.disabled = false;
      configure.disabled = !running;
      await loadClients();
    }
  }

  open.onclick = () => {
    feedback.textContent = hint;
    result.hidden = true;
    dialog.showModal();
    update();
  };
  $("mcpClose").onclick = () => dialog.close();
  toggle.onclick = () => update(true);
  configure.onchange = renderClients;
  url.onclick = () => url.select();
  copy.onclick = async () => {
    try {
      await writeClipboard(url.value);
      feedback.textContent = "已复制完整 URL，请只交给可信客户端。";
    } catch (err) {
      url.select();
      feedback.textContent = "复制失败，可手动复制选中的 URL。" + String(err);
    }
  };
  window.addEventListener("DOMContentLoaded", () => update());
  window.addEventListener("focus", () => update());
})();
