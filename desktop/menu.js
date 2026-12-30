function menuTemplate(platform, packaged) {
  const view = [
    { role: "zoomIn" },
    { role: "zoomOut" },
    { role: "resetZoom" },
    { role: "zoomIn", accelerator: "CommandOrControl+=", visible: false, acceleratorWorksWhenHidden: true },
    { role: "zoomIn", accelerator: "CommandOrControl+numadd", visible: false, acceleratorWorksWhenHidden: true },
    { role: "zoomOut", accelerator: "CommandOrControl+numsub", visible: false, acceleratorWorksWhenHidden: true },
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
      { role: "fileMenu" },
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
