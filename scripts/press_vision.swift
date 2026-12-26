// Optional, explicitly compiled local OCR helper for macOS 12 or later.
// swiftc -O scripts/press_vision.swift -o /absolute/bin/civic-press-vision
import Foundation
import ImageIO
import Vision

private func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(1)
}

@available(macOS 12.0, *)
private func run() throws {
    let args = CommandLine.arguments
    let request = VNRecognizeTextRequest()
    request.recognitionLevel = .accurate
    request.usesLanguageCorrection = false
    if args.count == 2 && args[1] == "--version" {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        print("civic-press-vision 1 macOS \(v.majorVersion).\(v.minorVersion).\(v.patchVersion) revision \(request.revision)")
        return
    }
    let languages = try request.supportedRecognitionLanguages()
    if args.count == 2 && args[1] == "--languages" {
        print(languages.joined(separator: "\n"))
        return
    }
    guard args.count == 3, args[1] == "--language", languages.contains(args[2]) else {
        fail("Expected --language followed by a tag from --languages")
    }
    request.recognitionLanguages = [args[2]]
    var input = Data()
    while let chunk = try FileHandle.standardInput.read(upToCount: 65536), !chunk.isEmpty {
        guard input.count + chunk.count <= (32 << 20) else { fail("Image too large") }
        input.append(chunk)
    }
    guard let source = CGImageSourceCreateWithData(input as CFData, nil),
          let format = CGImageSourceGetType(source) as String?,
          format == "public.png" || format == "public.jpeg",
          CGImageSourceGetCount(source) == 1,
          let info = CGImageSourceCopyPropertiesAtIndex(source, 0, nil) as? [String: Any],
          let w = info[kCGImagePropertyPixelWidth as String] as? Int,
          let h = info[kCGImagePropertyPixelHeight as String] as? Int,
          w > 0, h > 0, w <= 16384, h <= 16384, w * h <= 32_000_000,
          let page = CGImageSourceCreateImageAtIndex(source, 0, nil) else {
        fail("Expected one bounded JPEG or PNG page")
    }
    let handler = VNImageRequestHandler(cgImage: page, options: [:])
    try handler.perform([request])
    var output = Data()
    for observation in request.results ?? [] {
        guard let line = observation.topCandidates(1).first?.string else { continue }
        output.append(contentsOf: line.utf8)
        output.append(10)
        guard output.count <= 524288 else { fail("Text too large") }
    }
    try FileHandle.standardOutput.write(contentsOf: output)
}

if #available(macOS 12.0, *) {
    do { try run() } catch { fail("Local Vision recognition failed") }
} else {
    fail("Local Vision recognition requires macOS 12 or later")
}
