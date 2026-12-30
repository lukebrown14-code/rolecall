function menuTemplate(platform, packaged) {
  const view = [
    { role: "zoomIn" },
    { role: "zoomOut" },
    { role: "resetZoom" },
  ];
  if (!packaged) {
    view.push(
      { type: "separator" },
      { role: "reload" },
      { role: "forceReload" },
      { role: "toggleDevTools" },
    );
  }

  const menus = [
    { role: "editMenu" },
    { label: "View", submenu: view },
  ];
  if (platform === "darwin") {
    return [
      { role: "appMenu" },
      ...menus,
      { role: "windowMenu" },
    ];
  }
  return [
    { label: "File", submenu: [{ role: "close" }, { role: "quit" }] },
    ...menus,
  ];
}

function installMenu(app, Menu) {
  Menu.setApplicationMenu(Menu.buildFromTemplate(menuTemplate(process.platform, app.isPackaged)));
}

module.exports = { installMenu, menuTemplate };
