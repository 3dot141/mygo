import PhotosUI
import UIKit
import UniformTypeIdentifiers

final class ImagePickerPlugin: NSObject, MyGoPlugin, PHPickerViewControllerDelegate, UIImagePickerControllerDelegate, UINavigationControllerDelegate, UIAdaptivePresentationControllerDelegate {
    /// The calls that wait for the user, by the picker each shows.
    private var waiting: [UIViewController: PluginReply] = [:]
    private var waitingKind: [UIViewController: String] = [:]

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        switch method {
        case "pick":
            let kind = args["kind"] as? String ?? "images"
            var cfg = PHPickerConfiguration()
            switch kind {
            case "videos": cfg.filter = .videos
            case "any": cfg.filter = .any(of: [.images, .videos])
            default: cfg.filter = .images
            }
            let limit = args["limit"] as? Int ?? 1
            cfg.selectionLimit = limit < 0 ? 0 : limit
            cfg.preferredAssetRepresentationMode = .current
            let vc = PHPickerViewController(configuration: cfg)
            vc.delegate = self
            waitingKind[vc] = kind
            show(vc, reply)
        case "capture":
            guard UIImagePickerController.isSourceTypeAvailable(.camera) else {
                reply(.failure(PluginFailure("NoCamera", "the device has no camera")))
                return
            }
            let vc = UIImagePickerController()
            vc.sourceType = .camera
            vc.delegate = self
            show(vc, reply)
        default:
            reply(.failure(PluginFailure("NoMethod", method)))
        }
    }

    private func preferredTypeIdentifier(for provider: NSItemProvider, kind: String) -> String? {
        let wantsVideo = kind == "videos"
        let hasMovie = provider.hasItemConformingToTypeIdentifier(UTType.movie.identifier)
        let hasImage = provider.hasItemConformingToTypeIdentifier(UTType.image.identifier)
        if hasMovie && (wantsVideo || !hasImage) {
            for id in provider.registeredTypeIdentifiers {
                if let ut = UTType(id), ut.conforms(to: .movie) {
                    return id
                }
            }
            return UTType.movie.identifier
        }
        if hasImage {
            for id in provider.registeredTypeIdentifiers {
                if let ut = UTType(id), ut.conforms(to: .image) {
                    return id
                }
            }
            return UTType.image.identifier
        }
        return provider.registeredTypeIdentifiers.first
    }

    private func show(_ vc: UIViewController, _ reply: @escaping PluginReply) {
        waiting[vc] = reply
        vc.presentationController?.delegate = self
        PluginHost.present(vc)
    }

    /// The user swiped a picker away, which its own delegate does not hear of.
    func presentationControllerDidDismiss(_ c: UIPresentationController) {
        let vc = c.presentedViewController
        waitingKind.removeValue(forKey: vc)
        waiting.removeValue(forKey: vc)?(.success(vc is PHPickerViewController ? ["paths": [String]()] : ["path": ""]))
    }

    func picker(_ vc: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        vc.dismiss(animated: true)
        let kind = waitingKind.removeValue(forKey: vc) ?? "images"
        guard let reply = waiting.removeValue(forKey: vc) else { return }
        let group = DispatchGroup()
        let dir = NSTemporaryDirectory() + UUID().uuidString
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        var paths = [String?](repeating: nil, count: results.count)
        let lock = NSLock()
        for (i, r) in results.enumerated() {
            let p = r.itemProvider
            guard let type = preferredTypeIdentifier(for: p, kind: kind) else { continue }
            group.enter()
            p.loadFileRepresentation(forTypeIdentifier: type) { url, _ in
                defer { group.leave() }
                guard let url else { return }
                var fileName = url.lastPathComponent
                if (fileName as NSString).pathExtension.isEmpty,
                   let ext = UTType(type)?.preferredFilenameExtension, !ext.isEmpty {
                    fileName += "." + ext
                }
                let to = URL(fileURLWithPath: dir).appendingPathComponent("\(i)-" + fileName)
                if (try? FileManager.default.copyItem(at: url, to: to)) != nil {
                    lock.lock()
                    paths[i] = to.path
                    lock.unlock()
                }
            }
        }
        group.notify(queue: .main) { reply(.success(["paths": paths.compactMap { $0 }])) }
    }

    /// Converts wide-gamut (Display P3 / HDR) camera photos to upright 8-bit sRGB JPEG.
    private static func encodeSRGBJPEG(from image: UIImage, quality: CGFloat) -> Data? {
        let pxW = Int(round(image.size.width * image.scale))
        let pxH = Int(round(image.size.height * image.scale))
        guard pxW > 0, pxH > 0, let srgb = CGColorSpace(name: CGColorSpace.sRGB) else {
            return image.jpegData(compressionQuality: quality)
        }
        let bitmapInfo = CGImageAlphaInfo.noneSkipLast.rawValue | CGBitmapInfo.byteOrder32Big.rawValue
        guard let ctx = CGContext(
            data: nil,
            width: pxW,
            height: pxH,
            bitsPerComponent: 8,
            bytesPerRow: pxW * 4,
            space: srgb,
            bitmapInfo: bitmapInfo
        ) else {
            return image.jpegData(compressionQuality: quality)
        }
        ctx.interpolationQuality = .high
        ctx.translateBy(x: 0, y: CGFloat(pxH))
        ctx.scaleBy(x: 1, y: -1)
        UIGraphicsPushContext(ctx)
        image.draw(in: CGRect(x: 0, y: 0, width: pxW, height: pxH))
        UIGraphicsPopContext()
        guard let cg = ctx.makeImage() else {
            return image.jpegData(compressionQuality: quality)
        }
        return UIImage(cgImage: cg, scale: 1, orientation: .up).jpegData(compressionQuality: quality)
    }

    func imagePickerController(_ vc: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
        vc.dismiss(animated: true)
        guard let reply = waiting.removeValue(forKey: vc) else { return }
        guard let image = info[.originalImage] as? UIImage, let jpeg = Self.encodeSRGBJPEG(from: image, quality: 0.9) else {
            reply(.failure(PluginFailure("Failed", "no photo")))
            return
        }
        let path = NSTemporaryDirectory() + UUID().uuidString + ".jpg"
        do {
            try jpeg.write(to: URL(fileURLWithPath: path))
            reply(.success(["path": path]))
        } catch {
            reply(.failure(PluginFailure("Failed", error.localizedDescription)))
        }
    }

    func imagePickerControllerDidCancel(_ vc: UIImagePickerController) {
        vc.dismiss(animated: true)
        waiting.removeValue(forKey: vc)?(.success(["path": ""]))
    }
}
