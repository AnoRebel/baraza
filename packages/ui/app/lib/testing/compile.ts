import { readFileSync } from "node:fs";

import ts from "typescript";
import * as vue from "vue";
import { compileScript, parse } from "vue/compiler-sfc";

/**
 * Compiles a component's file so that a test can render it.
 *
 * For tests only. They run without Nuxt or its build, so what the component
 * imports is handed in here by the name it is imported under, and what Nuxt
 * would import for it is given as globals by the test.
 */
export function compileComponent(
  file: string,
  imports: Record<string, unknown> = {},
): vue.Component {
  const { descriptor } = parse(readFileSync(file, "utf8"), { filename: file });
  const script = compileScript(descriptor, { id: "tested", inlineTemplate: true });
  const js = ts.transpileModule(script.content, {
    compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
  }).outputText;

  const body = js
    .replace(
      /import\s*\{([^}]*)\}\s*from\s*["']([^"']+)["'];?/g,
      (_, names: string, from: string) =>
        `const {${names.replace(/\s+as\s+/g, ": ")}} = __modules[${JSON.stringify(from)}];`,
    )
    .replace(
      /import\s*\*\s*as\s+(\w+)\s+from\s*["']([^"']+)["'];?/g,
      (_, name: string, from: string) => `const ${name} = __modules[${JSON.stringify(from)}];`,
    )
    .replace(
      /import\s+(\w+)\s+from\s*["']([^"']+)["'];?/g,
      (_, name: string, from: string) => `const ${name} = __modules[${JSON.stringify(from)}];`,
    )
    .replace(/export default/, "return");
  return new Function("__modules", body)({ vue, ...imports }) as vue.Component;
}

/** Puts a component on a page of its own, with properties that can be changed. */
export function showComponent(
  component: vue.Component,
  props: Record<string, unknown>,
  parts: Record<string, vue.Component> = {},
) {
  const given = vue.reactive({ ...props });
  const root = document.body.appendChild(document.createElement("div"));
  const app = vue.createApp({ render: () => vue.h(component, given) });
  for (const [name, part] of Object.entries(parts)) app.component(name, part);
  app.mount(root);
  return { root, given, close: () => app.unmount() };
}

/** Waits for what was started, and for it to be drawn. */
export const settled = () => new Promise((done) => setTimeout(done));
