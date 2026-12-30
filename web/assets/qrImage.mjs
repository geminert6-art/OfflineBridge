// Validate actual still-image container headers/dimensions before image decode.
export const MAX_QR_IMAGE_BYTES = 16 * 1024 * 1024;
export const MAX_QR_IMAGE_PIXELS = 16_000_000;
const EDGE = 4096,
  PIXELS = MAX_QR_IMAGE_PIXELS,
  MAX_SEGMENTS = 8192;
const invalid = () => {
  throw Error(
    'Choose a valid still PNG, JPEG or WebP QR image (up to 16 MiB, 4096 pixels per side and 16 megapixels), or paste the invitation.',
  );
};
function dimensions(width, height, mime) {
  if (
    !Number.isInteger(width) ||
    !Number.isInteger(height) ||
    width < 1 ||
    height < 1 ||
    width > EDGE ||
    height > EDGE ||
    width * height > PIXELS
  )
    invalid();
  return { width, height, mime };
}
const str = (b, i, s) => {
  if (i < 0 || i + s.length > b.length) return false;
  for (let j = 0; j < s.length; j++) if (b[i + j] !== s.charCodeAt(j)) return false;
  return true;
};
function png(b, d) {
  if (b.length < 45 || !str(b, 12, 'IHDR') || d.getUint32(8) !== 13) invalid();
  const result = dimensions(d.getUint32(16), d.getUint32(20), 'image/png');
  let pos = 8,
    sawData = false,
    seenHeader = false,
    segments = 0;
  while (pos + 12 <= b.length) {
    if (++segments > MAX_SEGMENTS) invalid();
    const n = d.getUint32(pos),
      next = pos + 12 + n;
    if (next > b.length) invalid();
    if (str(b, pos + 4, 'IHDR')) {
      if (seenHeader || pos !== 8 || n !== 13) invalid();
      seenHeader = true;
    }
    if (str(b, pos + 4, 'acTL') || str(b, pos + 4, 'fcTL') || str(b, pos + 4, 'fdAT')) invalid();
    if (str(b, pos + 4, 'IDAT')) sawData = true;
    if (str(b, pos + 4, 'IEND')) {
      if (n !== 0 || !sawData || next !== b.length) invalid();
      return result;
    }
    pos = next;
  }
  return invalid();
}
function jpeg(b, d) {
  let pos = 2,
    frame = null,
    scan = false,
    entropy = false,
    segments = 0;
  const sof = new Set([
    0xc0, 0xc1, 0xc2, 0xc3, 0xc5, 0xc6, 0xc7, 0xc9, 0xca, 0xcb, 0xcd, 0xce, 0xcf,
  ]);
  while (pos < b.length) {
    if (entropy) {
      while (pos < b.length && b[pos] !== 0xff) pos++;
      if (pos >= b.length) invalid();
    } else if (b[pos] !== 0xff) invalid();
    while (pos < b.length && b[pos] === 0xff) pos++;
    if (pos >= b.length) invalid();
    const marker = b[pos++];
    if (entropy && (marker === 0 || (marker >= 0xd0 && marker <= 0xd7))) continue;
    entropy = false;
    if (marker === 0xd9) {
      if (!frame || !scan || pos !== b.length) invalid();
      return frame;
    }
    if (
      marker === 0xd8 ||
      marker === 0 ||
      (marker >= 0xd0 && marker <= 0xd7) ||
      marker === 1 ||
      marker === 0xdc
    )
      invalid();
    if (++segments > MAX_SEGMENTS || pos + 2 > b.length) invalid();
    const n = d.getUint16(pos),
      end = pos + n;
    if (n < 2 || end > b.length) invalid();
    if (sof.has(marker)) {
      if (frame || scan || ![0xc0, 0xc1, 0xc2].includes(marker) || n < 11) invalid();
      const components = b[pos + 7];
      if (!components || n !== 8 + 3 * components) invalid();
      frame = dimensions(d.getUint16(pos + 5), d.getUint16(pos + 3), 'image/jpeg');
    }
    if (marker === 0xda) {
      if (!frame || n < 6 || b[pos + 2] === 0 || n !== 6 + 2 * b[pos + 2]) invalid();
      scan = true;
      entropy = true;
    }
    pos = end;
  }
  return invalid();
}
function webp(b, d) {
  if (b.length < 20 || d.getUint32(4, true) + 8 !== b.length) invalid();
  let pos = 12,
    canvas = null,
    picture = null,
    segments = 0;
  while (pos + 8 <= b.length) {
    if (++segments > MAX_SEGMENTS) invalid();
    const n = d.getUint32(pos + 4, true),
      data = pos + 8,
      end = data + n,
      next = end + (n & 1);
    if (next > b.length) invalid();
    if (str(b, pos, 'ANIM') || str(b, pos, 'ANMF')) invalid();
    if (str(b, pos, 'VP8X')) {
      if (
        canvas ||
        picture ||
        pos !== 12 ||
        n !== 10 ||
        b[data] & 0xc3 ||
        b[data + 1] ||
        b[data + 2] ||
        b[data + 3]
      )
        invalid();
      canvas = dimensions(
        1 + b[data + 4] + 256 * b[data + 5] + 65536 * b[data + 6],
        1 + b[data + 7] + 256 * b[data + 8] + 65536 * b[data + 9],
        'image/webp',
      );
    } else if (str(b, pos, 'VP8 ')) {
      if (
        picture ||
        n < 10 ||
        b[data] & 1 ||
        b[data + 3] !== 0x9d ||
        b[data + 4] !== 1 ||
        b[data + 5] !== 0x2a
      )
        invalid();
      picture = dimensions(
        d.getUint16(data + 6, true) & 0x3fff,
        d.getUint16(data + 8, true) & 0x3fff,
        'image/webp',
      );
    } else if (str(b, pos, 'VP8L')) {
      if (picture || n < 5 || b[data] !== 0x2f) invalid();
      const bits = d.getUint32(data + 1, true);
      if (bits >>> 29) invalid();
      picture = dimensions((bits & 0x3fff) + 1, ((bits >>> 14) & 0x3fff) + 1, 'image/webp');
    }
    pos = next;
  }
  if (
    pos !== b.length ||
    !picture ||
    (canvas && (canvas.width !== picture.width || canvas.height !== picture.height))
  )
    invalid();
  return picture;
}
export function inspectQRImageHeader(bytes) {
  const b = bytes instanceof Uint8Array ? bytes : new Uint8Array(bytes);
  if (b.length < 12 || b.length > MAX_QR_IMAGE_BYTES) invalid();
  const d = new DataView(b.buffer, b.byteOffset, b.byteLength);
  if (b[0] === 0x89 && str(b, 1, 'PNG') && b[4] === 13 && b[5] === 10 && b[6] === 26 && b[7] === 10)
    return png(b, d);
  if (b[0] === 0xff && b[1] === 0xd8) return jpeg(b, d);
  if (str(b, 0, 'RIFF') && str(b, 8, 'WEBP')) return webp(b, d);
  return invalid();
}
