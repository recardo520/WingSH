import AppKit

// Store both resolutions so Finder keeps the same layout on Retina displays.
let size = NSSize(width: 640, height: 400)
let image = NSImage(size: size)
for scale in [1, 2] {
    guard let bitmap = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: 640 * scale, pixelsHigh: 400 * scale,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
    ), let context = NSGraphicsContext(bitmapImageRep: bitmap) else {
        fatalError("Cannot create the installation background")
    }
    bitmap.size = size
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = context
    context.cgContext.scaleBy(x: CGFloat(scale), y: CGFloat(scale))
    NSColor(calibratedWhite: 0.98, alpha: 1).setFill()
    NSRect(origin: .zero, size: size).fill()

    func text(_ value: String, y: CGFloat, font: NSFont, color: NSColor) {
        let paragraph = NSMutableParagraphStyle()
        paragraph.alignment = .center
        (value as NSString).draw(in: NSRect(x: 24, y: y, width: 592, height: 40),
            withAttributes: [.font: font, .foregroundColor: color, .paragraphStyle: paragraph])
    }
    text("安装 WingSH", y: 302, font: .systemFont(ofSize: 26, weight: .semibold),
         color: NSColor(calibratedWhite: 0.12, alpha: 1))
    text("将 WingSH 拖到 Applications 文件夹", y: 263,
         font: .systemFont(ofSize: 15), color: NSColor(calibratedWhite: 0.32, alpha: 1))
    text("Drag WingSH to Applications to install", y: 240,
         font: .systemFont(ofSize: 13), color: NSColor(calibratedWhite: 0.46, alpha: 1))

    let arrow = NSBezierPath()
    arrow.lineWidth = 3
    arrow.lineCapStyle = .round
    arrow.lineJoinStyle = .round
    arrow.move(to: NSPoint(x: 296, y: 180))
    arrow.line(to: NSPoint(x: 344, y: 180))
    arrow.move(to: NSPoint(x: 333, y: 191))
    arrow.line(to: NSPoint(x: 344, y: 180))
    arrow.line(to: NSPoint(x: 333, y: 169))
    NSColor(calibratedWhite: 0.55, alpha: 1).setStroke()
    arrow.stroke()
    NSGraphicsContext.restoreGraphicsState()
    image.addRepresentation(bitmap)
}
guard CommandLine.arguments.count == 2, let data = image.tiffRepresentation else {
    fatalError("Expected the background TIFF output path")
}
try data.write(to: URL(fileURLWithPath: CommandLine.arguments[1]))
