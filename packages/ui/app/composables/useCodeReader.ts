import type { BarcodeDetector } from "barcode-detector/ponyfill";

/** The reader itself could not be fetched, whatever it was to read. */
export class CouldNotLoad extends Error {}

/** Often enough to feel immediate, with time left for everything else. */
const BETWEEN_LOOKS = 150;

let reader: Promise<BarcodeDetector> | undefined;

/**
 * The reader, fetched the first time a code is to be read and kept after that.
 *
 * Its larger half is a file it would fetch from another company's server, so it
 * is told where this application serves the same one.
 */
function load() {
  reader ??= Promise.all([
    import("barcode-detector/ponyfill"),
    import("zxing-wasm/reader/zxing_reader.wasm?url"),
  ])
    .then(async ([{ BarcodeDetector, prepareZXingModule }, { default: file }]) => {
      await prepareZXingModule({ overrides: { locateFile: () => file }, fireImmediately: true });
      return new BarcodeDetector({ formats: ["qr_code"] });
    })
    .catch((cause: unknown) => {
      reader = undefined;
      throw new CouldNotLoad("the reader of codes could not be loaded", { cause });
    });
  return reader;
}

/** Reads QR codes on this device. Nothing it is given is sent anywhere. */
export function useCodeReader() {
  /** What the first code in a picture holds, or null where there is none. */
  async function fromPicture(file: Blob): Promise<string | null> {
    const [code] = await (await load()).detect(file);
    return code?.rawValue ?? null;
  }

  /** What the first code the camera sees holds, once it sees one. */
  async function fromVideo(el: HTMLVideoElement, signal?: AbortSignal): Promise<string> {
    const detector = await load();
    for (;;) {
      signal?.throwIfAborted();
      const [code] = el.readyState >= 2 ? await detector.detect(el) : [];
      signal?.throwIfAborted();
      if (code) return code.rawValue;
      await new Promise((resolve) => setTimeout(resolve, BETWEEN_LOOKS));
    }
  }

  return { fromPicture, fromVideo };
}
