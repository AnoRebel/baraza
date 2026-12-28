import href from "../assets/css/date-picker.css?url";

/*
 * The date picker and its stylesheet.
 *
 * Fetched when a calendar is first shown: together they are larger than Vue,
 * and only two dialogs have one, so they stay out of everybody's first load.
 *
 * The stylesheet is linked by its address, as the materials' is (materials.ts).
 * The bundler's own loader asks for one only once: after a failure, trying
 * again would show a calendar without it.
 */

let styled: Promise<void> | undefined;

function loadStyles(): Promise<void> {
  styled ??= new Promise((resolve, reject) => {
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = href;
    link.onload = () => resolve();
    link.onerror = () => {
      link.remove();
      styled = undefined;
      reject(new Error("The calendar's stylesheet could not be fetched."));
    };
    document.head.append(link);
  });
  return styled;
}

/** The date picker, ready to show. Fails if any of it cannot be fetched. */
export async function loadCalendar() {
  const [picker] = await Promise.all([
    // A named export in v14; the default export was removed.
    import("@vuepic/vue-datepicker").then(({ VueDatePicker }) => VueDatePicker),
    loadStyles(),
  ]);
  return picker;
}
