// Build-time vector rendition of web/assets/mark.svg. The native .icns uses
// the same three ridgelines and palette, inset for the macOS Dock.
import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers
let n = 1024
let cs = CGColorSpace(name: CGColorSpace.sRGB)!
guard let c = CGContext(data:nil,width:n,height:n,bitsPerComponent:8,bytesPerRow:n*4,space:cs,bitmapInfo:CGImageAlphaInfo.premultipliedLast.rawValue), CommandLine.arguments.count == 2 else { exit(1) }
func color(_ r:Int,_ g:Int,_ b:Int)->CGColor { CGColor(srgbRed:CGFloat(r)/255,green:CGFloat(g)/255,blue:CGFloat(b)/255,alpha:1) }
c.translateBy(x:80,y:944); c.scaleBy(x:14.4,y:-14.4)
c.setFillColor(color(29,57,50)); c.addPath(CGPath(roundedRect:CGRect(x:0,y:0,width:60,height:60),cornerWidth:14,cornerHeight:14,transform:nil)); c.fillPath()
c.setLineWidth(4.4); c.setLineCap(.round); c.setLineJoin(.round); c.setStrokeColor(color(217,241,177))
c.move(to:CGPoint(x:10,y:36.5)); c.addLine(to:CGPoint(x:21,y:25.5)); c.addCurve(to:CGPoint(x:29.3,y:25.5),control1:CGPoint(x:23.3,y:23.2),control2:CGPoint(x:27,y:23.2)); c.addLine(to:CGPoint(x:37,y:33)); c.strokePath()
c.move(to:CGPoint(x:22.5,y:27)); c.addLine(to:CGPoint(x:30.5,y:19)); c.addCurve(to:CGPoint(x:38.8,y:19),control1:CGPoint(x:32.8,y:16.7),control2:CGPoint(x:36.5,y:16.7)); c.addLine(to:CGPoint(x:49.8,y:30));c.strokePath()
c.setStrokeColor(color(231,172,128)); c.move(to:CGPoint(x:16.4,y:43.4));c.addLine(to:CGPoint(x:25.5,y:34.3));c.addCurve(to:CGPoint(x:33.8,y:34.3),control1:CGPoint(x:27.8,y:32),control2:CGPoint(x:31.5,y:32));c.addLine(to:CGPoint(x:38.7,y:39.2));c.strokePath()
guard let image=c.makeImage(),let dest=CGImageDestinationCreateWithURL(URL(fileURLWithPath:CommandLine.arguments[1]) as CFURL, UTType.png.identifier as CFString, 1,nil) else {exit(1)}
CGImageDestinationAddImage(dest,image,nil); if !CGImageDestinationFinalize(dest){exit(1)}
