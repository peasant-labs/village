import { readdirSync } from "node:fs";
import { join, relative, resolve, sep } from "node:path";

/** The source root the production guards walk. */
export const SOURCE_ROOT = resolve(process.cwd(), "src");

/** Test support (`src/test`) and every `testdata` fixture directory: they
 *  restate what the guards refuse on purpose. */
const SUPPORT_DIRECTORIES = new Set([join(SOURCE_ROOT, "test")]);
const FIXTURE_DIRECTORY = "testdata";

/** Unit, component and compile-time type tests, which never ship. */
const TEST_FILE = /\.(?:test|type-test)\.[cm]?[jt]sx?$/;

/**
 * Every production file under `root` whose name matches `extensions`. Tests,
 * test support and fixtures are left out, so a source guard checks what ships
 * against an independent statement of it rather than agreeing with itself.
 */
export function productionSourceFiles(extensions: RegExp, root: string = SOURCE_ROOT): string[] {
  const found: string[] = [];
  const walk = (dir: string): void => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const full = join(dir, entry.name);
      if (entry.isDirectory()) {
        if (entry.name === FIXTURE_DIRECTORY || SUPPORT_DIRECTORIES.has(full)) continue;
        walk(full);
        continue;
      }
      if (!extensions.test(entry.name) || TEST_FILE.test(entry.name)) continue;
      found.push(full);
    }
  };
  walk(root);
  return found;
}

/** A walked file as the repository spells it from `frontend/`, for messages
 *  and fixture paths. */
export function sourcePath(file: string): string {
  return relative(process.cwd(), file).split(sep).join("/");
}
