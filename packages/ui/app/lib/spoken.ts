import { shallowRef } from "vue";

import type { Language } from "./interface";

/**
 * The language dates are said in, which is that of the words around them:
 * plugins/interface.client.ts has it follow those. What is on the screen
 * follows in turn, since everything in dates.ts that is for reading asks for it.
 *
 * Apart from dates.ts, which is not needed before the first page is drawn.
 */
export const spoken = shallowRef<Language>("en");
