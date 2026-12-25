import type { Attachment } from "@baraza/types";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { inject, ref } from "vue";

/*
 * The addresses the webview is given for files.
 *
 * What the webview keeps, it keeps by address, so each person's have to be
 * their own. The composables that build them are the shared layer's, and only
 * what Nuxt and the native host provide is replaced.
 */

vi.mock("#bindings/api", () => ({
  Service: { CurrentServer: async () => "https://baraza.example" },
}));
vi.mock("~/lib/transport", () => ({ createWailsTransport: () => ({}) }));

const user = ref<{ id: string } | null>(null);
let provided: Map<unknown, unknown>;
vi.stubGlobal("defineNuxtPlugin", (plugin: unknown) => plugin);
vi.stubGlobal("ref", ref);
vi.stubGlobal("useAuth", () => ({ user }));
vi.stubGlobal("inject", ((key, otherwise) =>
  provided.has(key) ? provided.get(key) : otherwise) as typeof inject);

const { mediaBaseKey, useMediaBase } = await import("#layers/ui/app/composables/useMediaBase");
vi.stubGlobal("useMediaBase", useMediaBase);
const { useMediaUrl } = await import("#layers/ui/app/composables/useMediaUrl");
vi.stubGlobal("useMediaUrl", useMediaUrl);
vi.stubGlobal("useSensitiveMarks", () => ({ markOf: (attachment: unknown) => attachment }));
const { usePreviewSource } = await import("#layers/ui/app/composables/useSensitiveMedia");
const plugin = (await import("./media.client")).default as unknown as {
  setup(app: object): void;
};

const url = "/api/attachments/one";
const photo = { id: "one", previewUrl: `${url}/preview`, sensitive: true } as Attachment;

beforeEach(() => {
  provided = new Map();
  user.value = null;
});

describe("the address of a file", () => {
  it("is the application's own, and different for each person", () => {
    plugin.setup({
      vueApp: { provide: (key: unknown, value: unknown) => provided.set(key, value) },
    });
    const mediaUrl = useMediaUrl();

    user.value = { id: "amina" };
    expect(mediaUrl(url)).toBe(`${url}?for=amina`);
    user.value = { id: "bahati" };
    expect(mediaUrl(url)).toBe(`${url}?for=bahati`);
    expect(mediaUrl("https://store.example/one")).toBe("https://store.example/one");
  });

  it("can be asked for covered or uncovered as well", () => {
    plugin.setup({
      vueApp: { provide: (key: unknown, value: unknown) => provided.set(key, value) },
    });
    user.value = { id: "amina" };
    const previewSource = usePreviewSource();

    expect(previewSource(photo)).toBe(`${url}/preview?for=amina&reveal=1`);
    expect(previewSource(photo, true)).toBe(`${url}/preview?for=amina&cover=1`);
    expect(previewSource({ ...photo, sensitive: false })).toBe(`${url}/preview?for=amina`);
  });

  it("is the server's where no address is provided, as on the web", () => {
    expect(useMediaUrl()(url)).toBe(url);
    expect(usePreviewSource()(photo)).toBe(`${url}/preview?reveal=1`);

    provided.set(mediaBaseKey, () => "http://127.0.0.1:8099");
    expect(useMediaUrl()(url)).toBe(`http://127.0.0.1:8099${url}`);
  });
});
