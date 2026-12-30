"use strict";

document.addEventListener("click", async function (event) {
  const button = event.target.closest("button[data-ai-copy]");
  if (!button) return;

  const command = document.getElementById(button.dataset.aiCopy);
  const status = document.getElementById(button.dataset.aiCopy + "-status");
  status.textContent = "";
  try {
    await navigator.clipboard.writeText(command.textContent);
    status.textContent = button.dataset.aiCopy === "ai-mcp-command"
      ? "MCP command copied."
      : "Skill command copied.";
  } catch {
    const range = document.createRange();
    range.selectNodeContents(command);
    const selection = window.getSelection();
    selection.removeAllRanges();
    selection.addRange(range);
    status.textContent = "Could not copy the command. The command is selected for you to copy.";
  }
});
