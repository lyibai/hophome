"""生成链接用的系统库符号表（.tbd）。只含本项目用到的符号名，运行时用的是 Mac 自带的系统库。用法：stubs.py 输出目录"""
import sys, pathlib
F = {
 "CoreFoundation": """CFArrayAppendValue CFArrayCreateMutable CFArrayGetCount CFArrayGetValueAtIndex CFMachPortCreateRunLoopSource CFMachPortInvalidate CFRunLoopAddSource CFRunLoopGetCurrent CFRunLoopRunInMode CFRunLoopStop kCFRunLoopDefaultMode CFDataCreate CFDataGetBytePtr CFDataGetLength CFDateCreate CFEqual CFErrorCopyDescription CFErrorGetCode CFRelease CFRetain CFStringCreateExternalRepresentation CFStringCreateWithBytes""",
 "CoreGraphics": """CGGetActiveDisplayList CGMainDisplayID CGDisplayBounds CGDisplayCopyDisplayMode CGDisplayModeGetPixelWidth CGDisplayModeRelease CGDisplayCopyAllDisplayModes CGDisplayModeIsUsableForDesktopGUI CGDisplayModeGetWidth CGDisplayModeGetHeight CGBeginDisplayConfiguration CGConfigureDisplayWithDisplayMode CGCompleteDisplayConfiguration CGRestorePermanentDisplayConfiguration
  CGPreflightScreenCaptureAccess CGRequestScreenCaptureAccess CGPreflightPostEventAccess CGRequestPostEventAccess CGSessionCopyCurrentDictionary
  CGEventSourceCreate CGEventCreate CGEventGetLocation CGEventCreateMouseEvent CGEventCreateKeyboardEvent CGEventCreateScrollWheelEvent2 CGEventKeyboardSetUnicodeString
  CGEventSetIntegerValueField CGEventGetFlags CGEventSetFlags CGEventPost CGColorSpaceCreateDeviceRGB CGColorSpaceRelease CGBitmapContextCreate CGContextDrawImage CGContextRelease
  CGSetDisplayTransferByFormula CGGetDisplayTransferByFormula CGDisplayRestoreColorSyncSettings CGEventTapCreate CGEventTapEnable CGEventGetIntegerValueField
  CGPathCreateMutable CGPathCreateMutableCopy CGPathMoveToPoint CGPathAddLineToPoint CGPathRelease CGColorCreateGenericRGB CGColorRelease""",
 "CoreMedia": "CMSampleBufferGetImageBuffer CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer CMSampleBufferGetNumSamples",
 "CoreVideo": "CVPixelBufferLockBaseAddress CVPixelBufferUnlockBaseAddress CVPixelBufferGetBaseAddress CVPixelBufferGetBytesPerRow CVPixelBufferGetWidth CVPixelBufferGetHeight",
 "IOSurface": "IOSurfaceLock IOSurfaceUnlock IOSurfaceGetBaseAddress IOSurfaceGetBytesPerRow IOSurfaceGetWidth IOSurfaceGetHeight",
 "AudioToolbox": "AudioQueueNewOutput AudioQueueAllocateBuffer AudioQueueEnqueueBuffer AudioQueueStart AudioQueueDispose",
 "AppKit": "NSApplicationLoad | NSCursor NSImage NSBitmapImageRep NSPasteboard NSPasteboardItem NSWorkspace NSRunningApplication",
 "Foundation": "| NSString NSAutoreleasePool NSURL NSArray NSMutableArray NSData NSDictionary",
 "ScreenCaptureKit": "| SCShareableContent SCContentFilter SCStreamConfiguration SCStream",
 "Security": "SecCertificateCopyData SecCertificateCreateWithData SecPolicyCreateSSL SecTrustCopyCertificateChain SecTrustCreateWithCertificates SecTrustEvaluateWithError SecTrustSetVerifyDate",
}
V = {"AppKit": "C", "Foundation": "C"}  # 路径写错程序一启动就退出
OBJC = "objc_msgSend objc_msgSendSuper2 objc_alloc objc_alloc_init objc_opt_class objc_retain objc_release objc_autorelease objc_autoreleasePoolPush objc_autoreleasePoolPop _objc_empty_cache _objc_empty_vtable objc_getClass sel_registerName objc_setProperty objc_getProperty objc_enumerationMutation objc_retainAutorelease __objc_personality_v0 | NSObject"
T = "[ x86_64-macos, arm64-macos ]"
def tbd(path, name, spec):
    syms, _, cls = spec.partition("|")
    s = f"--- !tapi-tbd\ntbd-version:     4\ntargets:         {T}\ninstall-name:    '{name}'\nexports:\n  - targets:         {T}\n"
    if syms.split(): s += "    symbols:         [ " + ", ".join("_" + x for x in syms.split()) + " ]\n"
    if cls.split(): s += "    objc-classes:    [ " + ", ".join(cls.split()) + " ]\n"
    path.parent.mkdir(parents=True, exist_ok=True); path.write_text(s + "...\n")
out = pathlib.Path(sys.argv[1])
for f, spec in F.items():
    tbd(out / f"{f}.framework" / f"{f}.tbd", f"/System/Library/Frameworks/{f}.framework/Versions/{V.get(f, 'A')}/{f}", spec)
tbd(out / "libresolv.tbd", "/usr/lib/libresolv.9.dylib", "res_9_ninit res_9_nclose res_9_nsearch res_9_nquery res_9_init")
tbd(out / "libobjc.tbd", "/usr/lib/libobjc.A.dylib", OBJC)
