import { beforeEach, describe, expect, it, vi } from "vitest";

/* How the reader is loaded and asked. Real codes are read in the browser checks. */

const detect = vi.fn<(from: unknown) => Promise<{ rawValue: string }[]>>();
const prepare = vi.fn(async (_: { overrides: { locateFile: (path: string) => string } }) => ({}));
const formats = vi.fn();
vi.mock("barcode-detector/ponyfill", () => ({
  prepareZXingModule: prepare,
  BarcodeDetector: class {
    detect = detect;
    constructor(options: unknown) {
      formats(options);
    }
  },
}));

const camera = (readyState = 4) => ({ readyState }) as HTMLVideoElement;
const found = (rawValue: string) => [{ rawValue }];

beforeEach(() => {
  vi.resetModules();
  vi.clearAllMocks();
  detect.mockReset();
});
const reader = async () => (await import("./useCodeReader")).useCodeReader();

describe("the reader of codes", () => {
  it("is loaded once, for QR codes, with the file this baraza serves", async () => {
    detect.mockResolvedValue(found("Karibu"));
    const { fromPicture } = await reader();
    expect(prepare).not.toHaveBeenCalled();
    expect(await fromPicture(new Blob())).toBe("Karibu");
    expect(await fromPicture(new Blob())).toBe("Karibu");
    expect(prepare).toHaveBeenCalledTimes(1);
    expect(formats).toHaveBeenCalledWith({ formats: ["qr_code"] });
    const file = prepare.mock.calls[0]![0].overrides.locateFile("zxing_reader.wasm");
    expect(file).toMatch(/zxing_reader.*\.wasm/);
    expect(file).not.toMatch(/^(https?:)?\/\//);
  });

  it("says that a picture has no code, and when it could not be opened", async () => {
    const { fromPicture } = await reader();
    detect.mockResolvedValueOnce([]);
    expect(await fromPicture(new Blob())).toBeNull();
    detect.mockRejectedValueOnce(new Error("not a picture"));
    await expect(fromPicture(new Blob())).rejects.toThrow("not a picture");
  });

  it("is asked for again after it could not be loaded", async () => {
    prepare.mockRejectedValueOnce(new Error("offline"));
    detect.mockResolvedValue(found("Karibu"));
    const { fromPicture, CouldNotLoad } = {
      ...(await reader()),
      ...(await import("./useCodeReader")),
    };
    await expect(fromPicture(new Blob())).rejects.toThrow(CouldNotLoad);
    expect(await fromPicture(new Blob())).toBe("Karibu");
  });

  it("looks at the camera until there is a code, and not before there is a picture", async () => {
    const { fromVideo } = await reader();
    const el = camera(0);
    detect.mockResolvedValueOnce([]).mockResolvedValueOnce(found("Karibu"));
    const read = fromVideo(el);
    await new Promise((done) => setTimeout(done, 300));
    expect(detect).not.toHaveBeenCalled();
    Object.assign(el, { readyState: 4 });
    expect(await read).toBe("Karibu");
    expect(detect).toHaveBeenCalledTimes(2);
  });

  it("stops looking when told to", async () => {
    const { fromVideo } = await reader();
    detect.mockResolvedValue([]);
    const ending = new AbortController();
    const read = fromVideo(camera(), ending.signal);
    setTimeout(() => ending.abort(), 100);
    await expect(read).rejects.toMatchObject({ name: "AbortError" });
    const looked = detect.mock.calls.length;
    await new Promise((done) => setTimeout(done, 400));
    expect(detect).toHaveBeenCalledTimes(looked);
  });

  it("does not hand over what was read as it was told to stop", async () => {
    const { fromVideo } = await reader();
    const ending = new AbortController();
    detect.mockImplementation(async () => {
      ending.abort();
      return found("Karibu");
    });
    await expect(fromVideo(camera(), ending.signal)).rejects.toMatchObject({ name: "AbortError" });
  });
});
