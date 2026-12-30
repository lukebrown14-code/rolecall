// Packaging runs this on the staged executable (or .app) before signing.
import { flipFuses, FuseV1Options as Fuse, FuseVersion } from "@electron/fuses";

await flipFuses(process.argv[2], {
  version: FuseVersion.V1,
  strictlyRequireAllFuses: true, // Review new switches when upgrading Electron.
  [Fuse.RunAsNode]: false,
  [Fuse.EnableNodeOptionsEnvironmentVariable]: false,
  [Fuse.EnableNodeCliInspectArguments]: false,
  [Fuse.GrantFileProtocolExtraPrivileges]: false,
  [Fuse.WasmTrapHandlers]: false,
  [Fuse.LoadBrowserProcessSpecificV8Snapshot]: false,
  [Fuse.EnableCookieEncryption]: false, // No cookies on disk.
  // Revisit both if packaging adopts app.asar.
  [Fuse.EnableEmbeddedAsarIntegrityValidation]: false,
  [Fuse.OnlyLoadAppFromAsar]: false,
});
