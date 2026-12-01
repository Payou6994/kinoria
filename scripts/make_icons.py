"""Icônes Kinoria « Avant-première » : « k » ivoire à angles vifs et point carré vermillon (la marque « kinoria. »)
sur noir neutre. Rendu par remplissage de polygones avec anticrénelage, sans bibliothèque d'image.
Usage : python scripts/make_icons.py <dossier de sortie>, puis copier les PNG dans web/public/icons/ et
ios/Kinoria/Assets.xcassets/AppIcon.appiconset/ (icon-1024.png). Les icônes TV (tv/app/src/main/res/drawable)
reprennent le même dessin en vectoriel."""
import struct
import sys
import zlib

BG = (0x07, 0x07, 0x08)
IVORY = (0xF5, 0xF2, 0xE9)
VERMILLON = (0xFF, 0x5A, 0x36)

# Dessin sur une grille de 1024 ; dx centre l'ensemble.
DX = -40


def shapes(scale, shift):
    def poly(pts):
        return [((x + DX) * scale + shift, y * scale + shift) for x, y in pts]
    stem = poly([(250, 220), (380, 220), (380, 800), (250, 800)])
    arm = poly([(370, 520), (600, 360), (745, 360), (535, 520), (745, 800), (595, 800), (440, 600), (370, 648)])
    dot = poly([(785, 715), (870, 715), (870, 800), (785, 800)])
    return [(IVORY, [stem, arm]), (VERMILLON, [dot])]


def coverage(polys, size, ss=4):
    """Couverture (0..1) de chaque pixel par l'union des polygones (lignes sur-échantillonnées, bords exacts en x)."""
    cov = [[0.0] * size for _ in range(size)]
    for sy in range(size * ss):
        y = (sy + 0.5) / ss
        row = cov[int(sy // ss)]
        spans = []
        for pts in polys:
            xs = []
            n = len(pts)
            for i in range(n):
                (x1, y1), (x2, y2) = pts[i], pts[(i + 1) % n]
                if (y1 <= y < y2) or (y2 <= y < y1):
                    xs.append(x1 + (y - y1) * (x2 - x1) / (y2 - y1))
            xs.sort()
            spans += [(xs[i], xs[i + 1]) for i in range(0, len(xs) - 1, 2)]
        # Union des intervalles (les formes se touchent).
        spans.sort()
        merged = []
        for a, b in spans:
            if merged and a <= merged[-1][1]:
                merged[-1][1] = max(merged[-1][1], b)
            else:
                merged.append([a, b])
        for a, b in merged:
            a, b = max(a, 0.0), min(b, float(size))
            ia, ib = int(a), int(b)
            if ia == ib:
                if ia < size:
                    row[ia] += (b - a) / ss
                continue
            row[ia] += (ia + 1 - a) / ss
            for x in range(ia + 1, min(ib, size)):
                row[x] += 1.0 / ss
            if ib < size:
                row[ib] += (b - ib) / ss
    return cov


def render(size, inset=0.0):
    """inset : marge relative (icône « maskable » : contenu dans la zone sûre)."""
    scale = size / 1024 * (1 - 2 * inset)
    shift = size * inset
    img = [[list(BG) for _ in range(size)] for _ in range(size)]
    for color, polys in shapes(scale, shift):
        cov = coverage(polys, size)
        for y in range(size):
            for x in range(size):
                c = min(cov[y][x], 1.0)
                if c > 0:
                    px = img[y][x]
                    for k in range(3):
                        px[k] = round(px[k] * (1 - c) + color[k] * c)
    return img


def write_png(path, img):
    size = len(img)
    raw = b"".join(b"\x00" + bytes(v for px in row for v in px) for row in img)

    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)
    data = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0))
    data += chunk(b"IDAT", zlib.compress(raw, 9)) + chunk(b"IEND", b"")
    with open(path, "wb") as f:
        f.write(data)


if __name__ == "__main__":
    out = sys.argv[1]
    for name, size, inset in [("icon-1024.png", 1024, 0), ("icon-512.png", 512, 0), ("maskable-512.png", 512, 0.12),
                              ("icon-192.png", 192, 0), ("apple-touch-icon.png", 180, 0), ("favicon-32.png", 32, 0.02)]:
        write_png(f"{out}/{name}", render(size, inset))
        print(name)
