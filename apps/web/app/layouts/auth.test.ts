import { readFileSync } from "node:fs";
import { join } from "node:path";

import ts from "typescript";
import * as vue from "vue";
import { compileScript, parse } from "vue/compiler-sfc";
import * as serverRenderer from "vue/server-renderer";
import { describe, expect, it } from "vitest";

import en from "../../../../packages/ui/locales/en.json";

/*
 * How the sign-in screen introduces the server somebody is signing in to.
 *
 * Rendered rather than read, unlike most of the component checks, because the
 * rule here is about which text appears for which server description, and a
 * fallback can only be seen working by giving it something empty.
 *
 * Rendered on the server's renderer, so it needs no browser environment: the
 * layout's auto-imports are given as globals, the way Nuxt would inject them.
 */

const HERE = import.meta.dirname;
const source = readFileSync(join(HERE, "auth.vue"), "utf8");

const ONE_LINE =
  "Chat, projects, a directory and calls for any community, on a server it runs itself. Each server is a baraza, and barazas connect.";

function translate(key: string): string {
  const found = key
    .split(".")
    .reduce<unknown>((at, part) => (at as Record<string, unknown> | undefined)?.[part], en);
  // The key itself when missing, the way the real layer shows it, so a test
  // can tell a missing key from an empty string.
  return typeof found === "string" ? found : key;
}

/** Compiles the layout into a component, with its imports pointed at real modules. */
function compile(): vue.Component {
  const { descriptor } = parse(source, { filename: "auth.vue" });
  const script = compileScript(descriptor, {
    id: "auth",
    inlineTemplate: true,
    templateOptions: { ssr: true },
  });
  const js = ts.transpileModule(script.content, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
  }).outputText;

  const modules: Record<string, unknown> = { vue, "vue/server-renderer": serverRenderer };
  const body = js
    .replace(
      /import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["'];?/g,
      (_, names: string, from: string) =>
        `const {${names.replace(/\s+as\s+/g, ": ")}} = __modules[${JSON.stringify(from)}];`,
    )
    .replace(/export default/, "return");

  return new Function("__modules", body)(modules) as vue.Component;
}

interface Info {
  name: string;
  description: string;
  branding?: { name: string; initials: string };
}

async function render(info: Info): Promise<string> {
  const globals = globalThis as Record<string, unknown>;
  Object.assign(globals, {
    ref: vue.ref,
    computed: vue.computed,
    useMediaQuery: () => vue.ref(false),
    useI18n: () => ({ $t: translate, $ts: translate }),
    // Branding falls back the way the real composable's does.
    useServerInfo: () => ({
      info: vue.ref(info),
      branding: vue.computed(() => info.branding ?? { name: "Baraza", initials: "B" }),
    }),
  });

  const app = vue.createSSRApp(compile());
  return serverRenderer.renderToString(app);
}

describe("auth layout introduces the server", () => {
  it("shows the server's own name and description", async () => {
    const html = await render({ name: "Tanzania Developers Community", description: "X" });

    expect(html).toContain("Tanzania Developers Community");
    expect(html).toContain(">X<");
  });

  /*
   * The name the sidebar shows, so somebody signing in sees the same place
   * they arrive in.
   */
  it("prefers the name the server's branding gives", async () => {
    const html = await render({
      name: "Tanzania Developers Community",
      description: "X",
      branding: { name: "TDC Baraza", initials: "TB" },
    });

    expect(html).toContain(">TDC Baraza<");
    expect(html).not.toContain("Tanzania Developers Community");
  });

  it("describes a named server that gave no description with the one line", async () => {
    const html = await render({ name: "Tanzania Developers Community", description: "" });

    expect(html).toContain("Tanzania Developers Community");
    expect(html).toContain(ONE_LINE);
  });

  /*
   * A server that has not been given a name has not introduced itself, so
   * whatever its description says belongs to no name. The product introduces
   * itself instead.
   */
  it("introduces Baraza when the server has no name", async () => {
    const html = await render({ name: "", description: "A community on Baraza" });

    expect(html).toContain(">Baraza<");
    expect(html).toContain(ONE_LINE);
    expect(html).not.toContain("A community on Baraza<");
  });

  // The first time somebody meets the word, it comes with what it means.
  it("explains what a baraza is", async () => {
    const html = await render({ name: "Tanzania Developers Community", description: "X" });

    expect(html).toContain(translate("auth.barazaGloss"));
    expect(translate("auth.barazaGloss")).toBe(
      "A baraza is a server your community runs. Each one is its own place, and barazas can connect.",
    );
  });

  it("uses none of the fixed community keys", () => {
    expect(source).not.toMatch(/auth\.communityName|auth\.communityDescription/);
    expect(source).not.toContain("TDC");
    expect(Object.keys(en.auth)).not.toContain("communityName");
    expect(Object.keys(en.auth)).not.toContain("communityNameShort");
    expect(Object.keys(en.auth)).not.toContain("communityDescription");
  });
});
