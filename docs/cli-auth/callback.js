(function () {
  const params = new URLSearchParams(window.location.search);
  const code = (params.get("code") || "").trim();
  const state = (params.get("state") || "").trim();
  const err = (params.get("error") || "").trim();

  // 立即清理地址栏，避免一次性授权码留在浏览器历史记录中。
  window.history.replaceState(null, "", window.location.pathname);

  const statusEl = document.getElementById("status");
  const receiptEl = document.getElementById("receipt");
  const copyBtn = document.getElementById("copyBtn");
  if (!statusEl || !receiptEl || !copyBtn) return;

  if (err) {
    statusEl.textContent = "飞书授权已取消或失败（error=" + err + "），请返回终端重试。";
    return;
  }
  if (!code || !state) {
    statusEl.textContent = "回调缺少必需的 code 或 state 参数，请返回终端重新发起登录。";
    return;
  }

  const bytes = new TextEncoder().encode(JSON.stringify({ code: code, state: state }));
  let binary = "";
  for (let i = 0; i < bytes.length; i += 1) {
    binary += String.fromCharCode(bytes[i]);
  }
  const b64 = btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
  const receipt = "phcode_" + b64;

  statusEl.textContent = "授权成功！请复制下方一次性回执并提交给 perohub-cli auth login --complete-stdin：";
  receiptEl.textContent = receipt;
  receiptEl.hidden = false;
  copyBtn.hidden = false;

  copyBtn.addEventListener("click", async function () {
    try {
      await navigator.clipboard.writeText(receipt);
      copyBtn.textContent = "已复制（请尽快粘贴并在完成后关闭页面）";
    } catch (_) {
      copyBtn.textContent = "请手动全选上方回执复制";
    }
  });
})();
