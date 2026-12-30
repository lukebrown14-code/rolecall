const assert = require("node:assert/strict");
const test = require("node:test");
const { menuTemplate } = require("../menu");

const roles = (item) => item.submenu?.filter(({ visible }) => visible !== false)
  .map(({ role }) => role).filter(Boolean) ?? [];
const findRole = (items, role) => items.find((item) => item.role === role);
const findLabel = (items, label) => items.find((item) => item.label === label);

test("macOS uses standard app, edit, zoom and window menus", () => {
  const template = menuTemplate("darwin", true);
  assert.ok(findRole(template, "appMenu"));
  assert.ok(findRole(template, "fileMenu"), "macOS needs File > Close for Command+W");
  assert.ok(findRole(template, "editMenu"));
  assert.ok(findRole(template, "windowMenu"));
  assert.deepEqual(roles(findLabel(template, "View")), ["zoomIn", "zoomOut", "resetZoom"]);
});

test("Windows and Linux expose only file, edit and zoom actions", () => {
  for (const platform of ["win32", "linux"]) {
    const template = menuTemplate(platform, true);
    assert.deepEqual(roles(findLabel(template, "File")), ["close", "quit"]);
    assert.ok(findRole(template, "editMenu"));
    assert.deepEqual(roles(findLabel(template, "View")), ["zoomIn", "zoomOut", "resetZoom"]);
    assert.ok(!findRole(template, "appMenu"));
    assert.ok(!findRole(template, "windowMenu"));
  }
});

test("reload and developer tools are limited to development builds", () => {
  const released = menuTemplate("linux", true);
  const development = menuTemplate("linux", false);
  const releasedView = findLabel(released, "View").submenu;
  const developmentView = findLabel(development, "View").submenu;
  for (const role of ["reload", "forceReload", "toggleDevTools"]) {
    assert.ok(!releasedView.some((item) => item.role === role), `${role} is in the released menu`);
    assert.ok(developmentView.some((item) => item.role === role), `${role} is missing in development`);
  }
});

test("hidden zoom accelerators cover equals and keypad keys", () => {
  const view = findLabel(menuTemplate("linux", true), "View").submenu;
  const hidden = view.filter((item) => item.visible === false);
  assert.deepEqual(hidden.map(({ role, accelerator, acceleratorWorksWhenHidden }) =>
    [role, accelerator, acceleratorWorksWhenHidden]), [
    ["zoomIn", "CommandOrControl+=", true],
    ["zoomIn", "CommandOrControl+numadd", true],
    ["zoomOut", "CommandOrControl+numsub", true],
  ]);
});
