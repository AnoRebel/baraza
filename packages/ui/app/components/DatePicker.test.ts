// @vitest-environment jsdom
import { join } from "node:path";

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as vue from "vue";

import en from "../../locales/en.json";
import { dateLocale } from "../lib/dates";
import { spoken } from "../lib/spoken";
import { compileComponent, settled, showComponent } from "../lib/testing/compile";

/*
 * What is shown where the calendar will be: while it is fetched, when it could
 * not be, and once somebody has tried again.
 */

const loadCalendar = vi.fn();
const calendar = vue.defineComponent({
  props: {
    minDate: { type: Date, default: undefined },
    locale: { type: Object as () => ReturnType<typeof dateLocale>, default: undefined },
  },
  setup: (props) => () =>
    vue.h(
      "output",
      `Calendar from ${props.locale?.localize.month(0, { width: "wide" })} ${props.minDate?.getFullYear()}`,
    ),
});

let close: (() => void) | undefined;
let root: HTMLElement;
function mount() {
  const component = compileComponent(join(import.meta.dirname, "DatePicker.vue"), {
    "#layers/ui/app/lib/calendar": { loadCalendar },
    "#layers/ui/app/lib/dates": { dateLocale },
    "#layers/ui/app/components/ui/button": {
      Button: (_: object, { slots }: vue.SetupContext) =>
        vue.h("button", { type: "button" }, slots.default?.()),
    },
  });
  ({ root, close } = showComponent(component, { minDate: new Date(2027, 0, 1) }));
}
const alert = () => root.querySelector("[role=alert]");

beforeEach(() => {
  vi.stubGlobal("useI18n", () => ({
    $t: (key: string) =>
      key.split(".").reduce<unknown>((at, part) => (at as Record<string, unknown>)[part], en),
  }));
  vi.stubGlobal("shallowRef", vue.shallowRef);
  vi.stubGlobal("ref", vue.ref);
});
afterEach(() => {
  close?.();
  spoken.value = "en";
  document.body.innerHTML = "";
  loadCalendar.mockReset();
  vi.unstubAllGlobals();
});

describe("the calendar in a dialog", () => {
  it("says it is loading, and then is the calendar it was asked to be", async () => {
    loadCalendar.mockResolvedValue(calendar);
    mount();
    expect(root.textContent).toContain(en.room.loadingCalendar);
    await settled();
    expect(root.textContent).toBe("Calendar from January 2027");

    spoken.value = "sw";
    await settled();
    expect(root.textContent).toBe("Calendar from Januari 2027");
  });

  it("says that it could not be fetched, and fetches it when asked again", async () => {
    loadCalendar.mockRejectedValueOnce(new Error("offline")).mockResolvedValue(calendar);
    mount();
    await settled();
    expect(alert()?.textContent).toContain(en.room.calendarNotLoaded);
    expect(root.textContent).not.toContain(en.room.loadingCalendar);

    root.querySelector("button")!.focus();
    root.querySelector("button")!.click();
    await vue.nextTick();
    expect(alert()).toBeNull();
    expect(root.textContent).toContain(en.room.loadingCalendar);
    // The button has gone, and the keyboard stays where the calendar will be.
    expect(root.contains(document.activeElement)).toBe(true);

    await settled();
    expect(root.textContent).toBe("Calendar from January 2027");
  });

  it("says so again when it fails again", async () => {
    loadCalendar.mockRejectedValue(new Error("offline"));
    mount();
    await settled();
    root.querySelector("button")!.click();
    await settled();
    expect(alert()?.textContent).toContain(en.room.calendarNotLoaded);
    expect(loadCalendar).toHaveBeenCalledTimes(2);
  });
});
