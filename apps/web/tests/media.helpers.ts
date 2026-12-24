import { deflateSync } from "node:zlib";

/* Files small enough to make here, and real enough for the server and a browser. */

/** A picture of one colour, which is enough to have a preview. */
export function png(
  [red, green, blue]: [number, number, number],
  width = 160,
  height = 120,
): Buffer {
  const chunk = (type: string, data: Buffer) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    let crc = ~0;
    for (const byte of body) {
      crc ^= byte;
      for (let bit = 0; bit < 8; bit += 1) crc = (crc >>> 1) ^ (crc & 1 ? 0xedb88320 : 0);
    }
    const framed = Buffer.alloc(body.length + 8);
    framed.writeUInt32BE(data.length, 0);
    body.copy(framed, 4);
    framed.writeUInt32BE(~crc >>> 0, body.length + 4);
    return framed;
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header.set([8, 2, 0, 0, 0], 8);
  const line = Buffer.concat([Buffer.from([0]), Buffer.alloc(width * 3)]);
  for (let x = 0; x < width; x += 1) line.set([red, green, blue], 1 + x * 3);
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk("IHDR", header),
    chunk("IDAT", deflateSync(Buffer.concat(Array.from({ length: height }, () => line)))),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

/** Half a second of silence. */
export function wav(): Buffer {
  const samples = Buffer.alloc(4000, 128);
  const header = Buffer.alloc(44);
  header.write("RIFF", 0);
  header.writeUInt32LE(36 + samples.length, 4);
  header.write("WAVEfmt ", 8);
  header.writeUInt32LE(16, 16);
  header.writeUInt16LE(1, 20);
  header.writeUInt16LE(1, 22);
  header.writeUInt32LE(8000, 24);
  header.writeUInt32LE(8000, 28);
  header.writeUInt16LE(1, 32);
  header.writeUInt16LE(8, 34);
  header.write("data", 36);
  header.writeUInt32LE(samples.length, 40);
  return Buffer.concat([header, samples]);
}

/** Two frames, 32 by 24. */
export const gif = () =>
  Buffer.from(
    "R0lGODlhIAAYAIEAAMg8KAAAAAAAAAAAACH/C05FVFNDQVBFMi4wAwEAAAAh+QQAMgAAACwAAAAAIAAYAAAILwAB" +
      "CBxIsKDBgwgTKlzIsKHDhxAjSpxIsaLFixgzatzIsaPHjyBDihxJsqTJjQEBACH5BAEyAAEALAAAAAAgABgAgSg8" +
      "yAAAAAAAAAAAAAgvAAEIHEiwoMGDCBMqXMiwocOHECNKnEixosWLGDNq3Mixo8ePIEOKHEmypMmNAQEAOw==",
    "base64",
  );

/** One second, 64 by 36, with no sound. */
export const webm = () =>
  Buffer.from(
    "GkXfo59ChoEBQveBAULygQRC84EIQoKEd2VibUKHgQJChYECGFOAZwEAAAAAAAItEU2bdLpNu4tTq4QVSalmU6yB" +
      "oU27i1OrhBZUrmtTrIHYTbuMU6uEElTDZ1OsggE0TbuMU6uEHFO7a1OsggIX7AEAAAAAAABZAAAAAAAAAAAAAAAA" +
      "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" +
      "AAAAAAAAAAAAAAAAAAAVSalmsirXsYMPQkBNgI1MYXZmNjMuMTYuMTAwV0GNTGF2ZjYzLjE2LjEwMESJiECPQAAA" +
      "AAAAFlSua9euAQAAAAAAAE7XgQFzxYhMgS7H/Uuzl5yBACK1nIN1bmSIgQCGhVZfVlA4g4EBI+ODhB3NZQDgkLCB" +
      "QLqBJJqBAlWwhFW5gQFV7oEA7AEAAAAAAAACAAASVMNn/HNzoGPAgGfImkWjh0VOQ09ERVJEh41MYXZmNjMuMTYu" +
      "MTAwc3PWY8CLY8WITIEux/1Ls5dnyKFFo4dFTkNPREVSRIeUTGF2YzYzLjI0LjEwMCBsaWJ2cHhnyKFFo4hEVVJB" +
      "VElPTkSHkzAwOjAwOjAxLjAwMDAwMDAwMAAfQ7Z13eeBAKPAgQAAgFADAJ0BKkAAJAAARwiFhYiFhIgCAgJ1qgP4" +
      "AgcI4P30Js8uAP77aJf/PTNeYP8nP/25H+3I/25H/7bCAKOWgQH0ANEBAA4R2AAYABhYL/QACIwAABxTu2uRu4+z" +
      "gQC3iveBAfGCAbXwgQM=",
    "base64",
  );
