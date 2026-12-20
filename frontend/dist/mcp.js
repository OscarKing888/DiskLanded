"use strict";

// 独立于扫描状态。启停时以服务端返回的实际监听状态为准。
(() => {
  const dialog = $("mcpDialog"), open = $("mcpOpen"), state = $("mcpState");
  const toggle = $("mcpToggle"), url = $("mcpURL"), copy = $("mcpCopy");
  const feedback = $("mcpFeedback"), hint = feedback.textContent;
  let running = false, busy = false;

  function render(status) {
    running = status.running;
    state.dataset.state = open.dataset.state = running ? "running" : status.error ? "error" : "off";
    open.textContent = running ? "MCP · " + status.port : status.error ? "MCP 异常" : "MCP 已关闭";
    state.textContent = running ? "运行中 · 端口 " + status.port : status.error ? "服务异常" : "已关闭";
    toggle.textContent = running ? "停止服务" : status.error ? "重试" : "开启服务";
    toggle.classList.toggle("primary", !running);
    $("mcpError").hidden = !status.error;
    $("mcpError").textContent = status.error;
    if (url.value !== status.url) {
      url.value = status.url;
      feedback.textContent = hint;
    }
    copy.disabled = !running;
  }

  async function update(change = false) {
    if (busy) return;
    busy = true;
    toggle.disabled = true;
    try {
      render(change ? await api().SetMCPEnabled(!running) : await api().MCPStatus());
    } catch (err) {
      render({ running: false, url: "", error: String(err) });
    } finally {
      toggle.disabled = busy = false;
    }
  }

  open.onclick = () => {
    feedback.textContent = hint;
    dialog.showModal();
    update();
  };
  $("mcpClose").onclick = () => dialog.close();
  toggle.onclick = () => update(true);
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
