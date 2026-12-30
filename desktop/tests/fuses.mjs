import assert from "node:assert/strict";
import { FuseState, FuseV1Options, getCurrentFuseWire } from "@electron/fuses";

const wire = await getCurrentFuseWire(process.argv[2]);
for (const [name, index] of Object.entries(FuseV1Options)) {
  if (typeof index === "number") assert.equal(wire[index], FuseState.DISABLE, name);
}
