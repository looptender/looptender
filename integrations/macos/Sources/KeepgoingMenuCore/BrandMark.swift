import AppKit

public enum BrandMark {
    public static func image(size: CGFloat = 18) -> NSImage {
        let image = NSImage(size: NSSize(width: size, height: size), flipped: false) { rect in
            let scale = min(rect.width, rect.height) / 32
            func point(_ x: CGFloat, _ y: CGFloat) -> NSPoint {
                NSPoint(x: rect.minX + x * scale, y: rect.minY + (32 - y) * scale)
            }

            NSColor.black.set()

            let arc = NSBezierPath()
            arc.appendArc(
                withCenter: point(16.005496, 16.331501),
                radius: 10 * scale,
                startAngle: 34.9702,
                endAngle: 1.8997,
                clockwise: false
            )
            arc.lineWidth = 2.4 * scale
            arc.lineCapStyle = .square
            arc.stroke()

            let head = NSBezierPath()
            head.move(to: point(25.6, 6.2))
            head.line(to: point(25.6, 11.2))
            head.line(to: point(20.6, 11.2))
            head.lineWidth = 2.2 * scale
            head.lineCapStyle = .square
            head.lineJoinStyle = .miter
            head.stroke()

            let barOrigin = point(11, 14.5 + 3)
            let bar = NSRect(x: barOrigin.x, y: barOrigin.y, width: 10 * scale, height: 3 * scale)
            NSBezierPath(rect: bar).fill()

            return true
        }
        image.isTemplate = true
        return image
    }
}
