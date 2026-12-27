// 用到的 macOS 系统接口声明。只写用得到的，这样在 Linux 上就能交叉编译，不需要 Xcode 和 Apple 的 SDK
#ifndef OR_MAC_H
#define OR_MAC_H
#include <stdint.h>
#include <stdbool.h>
#include <stddef.h>
#include <dispatch/dispatch.h>
#include <objc/objc.h>
#include <objc/NSObject.h>

typedef double CGFloat;
typedef struct { CGFloat x, y; } CGPoint;
typedef struct { CGFloat width, height; } CGSize;
typedef struct { CGPoint origin; CGSize size; } CGRect;
typedef const void *CFTypeRef;
typedef struct __CFString *CFStringRef;
typedef struct __CFDictionary *CFDictionaryRef;
typedef struct __CFArray *CFArrayRef;
typedef long CFIndex;
typedef struct __CVBuffer *CVPixelBufferRef;
typedef struct opaqueCMSampleBuffer *CMSampleBufferRef;
typedef struct OpaqueCMBlockBuffer *CMBlockBufferRef;
typedef struct __IOSurface *IOSurfaceRef;
typedef struct CGDisplayStream *CGDisplayStreamRef;
typedef struct CGDisplayMode *CGDisplayModeRef;
typedef struct __CGEvent *CGEventRef;
typedef struct __CGEventSource *CGEventSourceRef;
typedef struct CGImage *CGImageRef;
typedef struct CGContext *CGContextRef;
typedef struct CGColorSpace *CGColorSpaceRef;
typedef struct { int64_t value; int32_t timescale; uint32_t flags; int64_t epoch; } CMTime;
typedef uint32_t CGDirectDisplayID;

extern void CFRelease(CFTypeRef);
extern unsigned char CFEqual(CFTypeRef, CFTypeRef);
extern CFTypeRef CFRetain(CFTypeRef);
extern CFIndex CFArrayGetCount(CFArrayRef);
extern const void *CFArrayGetValueAtIndex(CFArrayRef, CFIndex);

extern int CGGetActiveDisplayList(uint32_t max, CGDirectDisplayID *ids, uint32_t *n);
extern CGDirectDisplayID CGMainDisplayID(void);
extern CGRect CGDisplayBounds(CGDirectDisplayID);
extern CGDisplayModeRef CGDisplayCopyDisplayMode(CGDirectDisplayID);
extern size_t CGDisplayModeGetPixelWidth(CGDisplayModeRef);
extern CFArrayRef CGDisplayCopyAllDisplayModes(CGDirectDisplayID, CFDictionaryRef);
extern bool CGDisplayModeIsUsableForDesktopGUI(CGDisplayModeRef);
extern size_t CGDisplayModeGetWidth(CGDisplayModeRef);
extern size_t CGDisplayModeGetHeight(CGDisplayModeRef);
typedef struct _CGDisplayConfigRef *CGDisplayConfigRef;
extern int CGBeginDisplayConfiguration(CGDisplayConfigRef *);
extern int CGConfigureDisplayWithDisplayMode(CGDisplayConfigRef, CGDirectDisplayID, CGDisplayModeRef, CFDictionaryRef);
extern int CGCompleteDisplayConfiguration(CGDisplayConfigRef, uint32_t);
extern void CGRestorePermanentDisplayConfiguration(void);
extern void CGDisplayModeRelease(CGDisplayModeRef);
extern bool CGPreflightScreenCaptureAccess(void);
extern bool CGRequestScreenCaptureAccess(void);
extern bool CGPreflightPostEventAccess(void);
extern bool CGRequestPostEventAccess(void);
extern CFDictionaryRef CGSessionCopyCurrentDictionary(void);
typedef void (^CGDisplayStreamHandler)(int32_t status, uint64_t time, IOSurfaceRef surface, const void *update);
extern CGDisplayStreamRef CGDisplayStreamCreateWithDispatchQueue(CGDirectDisplayID, size_t w, size_t h, int32_t fmt, CFDictionaryRef, dispatch_queue_t, CGDisplayStreamHandler);
extern int CGDisplayStreamStart(CGDisplayStreamRef);
extern int CGDisplayStreamStop(CGDisplayStreamRef);

extern CGEventSourceRef CGEventSourceCreate(int32_t state);
extern CGEventRef CGEventCreate(CGEventSourceRef);
extern CGPoint CGEventGetLocation(CGEventRef);
extern CGEventRef CGEventCreateMouseEvent(CGEventSourceRef, uint32_t type, CGPoint, uint32_t button);
extern CGEventRef CGEventCreateKeyboardEvent(CGEventSourceRef, uint16_t key, bool down);
extern CGEventRef CGEventCreateScrollWheelEvent2(CGEventSourceRef, uint32_t unit, uint32_t count, int32_t w1, int32_t w2, int32_t w3);
extern void CGEventKeyboardSetUnicodeString(CGEventRef, unsigned long n, const uint16_t *s);
extern void CGEventSetIntegerValueField(CGEventRef, uint32_t field, int64_t v);
extern uint64_t CGEventGetFlags(CGEventRef);
extern void CGEventSetFlags(CGEventRef, uint64_t);
extern void CGEventPost(uint32_t tap, CGEventRef);

extern CGColorSpaceRef CGColorSpaceCreateDeviceRGB(void);
extern void CGColorSpaceRelease(CGColorSpaceRef);
extern CGContextRef CGBitmapContextCreate(void *data, size_t w, size_t h, size_t bpc, size_t bpr, CGColorSpaceRef, uint32_t info);
extern void CGContextDrawImage(CGContextRef, CGRect, CGImageRef);
extern void CGContextRelease(CGContextRef);

extern CVPixelBufferRef CMSampleBufferGetImageBuffer(CMSampleBufferRef);
extern int CVPixelBufferLockBaseAddress(CVPixelBufferRef, uint64_t);
extern int CVPixelBufferUnlockBaseAddress(CVPixelBufferRef, uint64_t);
extern void *CVPixelBufferGetBaseAddress(CVPixelBufferRef);
extern size_t CVPixelBufferGetBytesPerRow(CVPixelBufferRef);
extern size_t CVPixelBufferGetWidth(CVPixelBufferRef);
extern size_t CVPixelBufferGetHeight(CVPixelBufferRef);
extern int IOSurfaceLock(IOSurfaceRef, uint32_t, uint32_t *);
extern int IOSurfaceUnlock(IOSurfaceRef, uint32_t, uint32_t *);
extern void *IOSurfaceGetBaseAddress(IOSurfaceRef);
extern size_t IOSurfaceGetBytesPerRow(IOSurfaceRef);
extern size_t IOSurfaceGetWidth(IOSurfaceRef);
extern size_t IOSurfaceGetHeight(IOSurfaceRef);

typedef struct { uint32_t channels, bytes; void *data; } AudioBuffer;
typedef struct { uint32_t n; AudioBuffer b[8]; } AudioBufferList8;
extern int CMSampleBufferGetAudioBufferListWithRetainedBlockBuffer(CMSampleBufferRef, size_t *need, AudioBufferList8 *, size_t size, const void *a, const void *b, uint32_t flags, CMBlockBufferRef *);
extern long CMSampleBufferGetNumSamples(CMSampleBufferRef);

typedef struct __CFMachPort *CFMachPortRef;
typedef struct __CFRunLoop *CFRunLoopRef;
typedef struct __CFRunLoopSource *CFRunLoopSourceRef;
extern CFStringRef const kCFRunLoopDefaultMode;
extern CFRunLoopRef CFRunLoopGetCurrent(void);
extern int32_t CFRunLoopRunInMode(CFStringRef, double sec, unsigned char one);
extern void CFRunLoopStop(CFRunLoopRef);
extern void CFRunLoopAddSource(CFRunLoopRef, CFRunLoopSourceRef, CFStringRef);
extern CFRunLoopSourceRef CFMachPortCreateRunLoopSource(CFTypeRef, CFMachPortRef, CFIndex);
extern void CFMachPortInvalidate(CFMachPortRef);

typedef CGEventRef (*CGEventTapCallBack)(void *proxy, uint32_t type, CGEventRef, void *);
extern CFMachPortRef CGEventTapCreate(uint32_t tap, uint32_t place, uint32_t opts, uint64_t mask, CGEventTapCallBack, void *);
extern void CGEventTapEnable(CFMachPortRef, bool);
extern int64_t CGEventGetIntegerValueField(CGEventRef, uint32_t field);

extern int CGSetDisplayTransferByFormula(CGDirectDisplayID, float, float, float, float, float, float, float, float, float);
extern int CGGetDisplayTransferByFormula(CGDirectDisplayID, float *, float *, float *, float *, float *, float *, float *, float *, float *);
extern void CGDisplayRestoreColorSyncSettings(void);

typedef struct CGPath *CGPathRef;
typedef struct CGColor *CGColorRef;
extern CGPathRef CGPathCreateMutable(void);
extern CGPathRef CGPathCreateMutableCopy(CGPathRef);
extern void CGPathMoveToPoint(CGPathRef, const void *, CGFloat, CGFloat);
extern void CGPathAddLineToPoint(CGPathRef, const void *, CGFloat, CGFloat);
extern void CGPathRelease(CGPathRef);
extern CGColorRef CGColorCreateGenericRGB(CGFloat, CGFloat, CGFloat, CGFloat);
extern void CGColorRelease(CGColorRef);

extern bool NSApplicationLoad(void);
extern id objc_getClass(const char *);

@class NSString, NSArray, NSData, NSError, NSURL;
@interface NSString : NSObject
+ (NSString *)stringWithUTF8String:(const char *)s;
- (const char *)UTF8String;
@end
@interface NSArray : NSObject
- (unsigned long)count;
- (id)objectAtIndex:(unsigned long)i;
+ (NSArray *)array;
@end
@interface NSMutableArray : NSArray
- (void)addObject:(id)o;
@end
@interface NSDictionary : NSObject
- (id)objectForKey:(id)k;
@end
@interface NSNumber : NSObject
- (BOOL)boolValue;
@end
@interface NSData : NSObject
+ (NSData *)dataWithBytes:(const void *)p length:(unsigned long)n;
- (const void *)bytes;
- (unsigned long)length;
@end
@interface NSURL : NSObject
+ (NSURL *)URLWithString:(NSString *)s;
+ (NSURL *)fileURLWithPath:(NSString *)s;
- (NSString *)path;
@end
@interface NSError : NSObject
- (long)code;
- (NSString *)localizedDescription;
@end
@interface NSAutoreleasePool : NSObject
- (void)drain;
@end

@interface NSImage : NSObject
- (CGSize)size;
- (CGImageRef)CGImageForProposedRect:(CGRect *)r context:(id)c hints:(id)h;
@end
@interface NSCursor : NSObject
+ (NSCursor *)currentSystemCursor;
- (NSImage *)image;
- (CGPoint)hotSpot;
@end
@interface NSBitmapImageRep : NSObject
+ (NSBitmapImageRep *)imageRepWithData:(NSData *)d;
- (NSData *)representationUsingType:(unsigned long)t properties:(id)p;
@end
@interface NSPasteboardItem : NSObject
- (NSString *)stringForType:(NSString *)t;
@end
@interface NSPasteboard : NSObject
+ (NSPasteboard *)generalPasteboard;
- (long)changeCount;
- (long)clearContents;
- (NSString *)stringForType:(NSString *)t;
- (NSData *)dataForType:(NSString *)t;
- (BOOL)setString:(NSString *)s forType:(NSString *)t;
- (BOOL)setData:(NSData *)d forType:(NSString *)t;
- (BOOL)writeObjects:(NSArray *)a;
- (NSArray *)pasteboardItems;
@end
/* 下面几个类只按名字在运行时查找，不参与链接 */
@interface NSWindow : NSObject
- (id)initWithContentRect:(CGRect)r styleMask:(unsigned long)m backing:(unsigned long)b defer:(BOOL)d;
- (void)setReleasedWhenClosed:(BOOL)b;
- (void)setOpaque:(BOOL)b;
- (void)setHasShadow:(BOOL)b;
- (void)setIgnoresMouseEvents:(BOOL)b;
- (void)setBackgroundColor:(id)c;
- (void)setLevel:(long)l;
- (void)setCollectionBehavior:(unsigned long)b;
- (void)setCanBecomeVisibleWithoutLogin:(BOOL)b;
- (id)contentView;
- (void)orderFrontRegardless;
- (void)orderOut:(id)s;
- (void)close;
@end
@interface NSColor : NSObject
+ (id)clearColor;
@end
@interface NSView : NSObject
- (void)setWantsLayer:(BOOL)b;
- (id)layer;
@end
@interface CAShapeLayer : NSObject
+ (id)layer;
- (void)addSublayer:(id)l;
- (void)setPath:(CGPathRef)p;
- (void)setStrokeColor:(CGColorRef)c;
- (void)setFillColor:(CGColorRef)c;
- (void)setLineWidth:(CGFloat)w;
- (void)setLineCap:(NSString *)s;
- (void)setLineJoin:(NSString *)s;
@end
@interface CATransaction : NSObject
+ (void)begin;
+ (void)commit;
+ (void)flush;
+ (void)setDisableActions:(BOOL)b;
@end
@interface NSRunningApplication : NSObject
- (int)processIdentifier;
@end
@interface NSWorkspace : NSObject
+ (NSWorkspace *)sharedWorkspace;
- (NSRunningApplication *)frontmostApplication;
@end

@interface SCDisplay : NSObject
- (CGDirectDisplayID)displayID;
@end
@interface SCShareableContent : NSObject
+ (void)getShareableContentExcludingDesktopWindows:(BOOL)a onScreenWindowsOnly:(BOOL)b completionHandler:(void (^)(SCShareableContent *, NSError *))h;
- (NSArray *)displays;
@end
@interface SCContentFilter : NSObject
- (instancetype)initWithDisplay:(SCDisplay *)d excludingWindows:(NSArray *)w;
@end
@interface SCStreamConfiguration : NSObject
- (void)setWidth:(size_t)w;
- (void)setHeight:(size_t)h;
- (void)setMinimumFrameInterval:(CMTime)t;
- (void)setPixelFormat:(uint32_t)f;
- (void)setShowsCursor:(BOOL)b;
- (void)setQueueDepth:(long)n;
- (void)setColorSpaceName:(CFStringRef)s;
- (void)setCapturesAudio:(BOOL)b;
- (void)setExcludesCurrentProcessAudio:(BOOL)b;
- (void)setSampleRate:(long)n;
- (void)setChannelCount:(long)n;
@end
@interface SCStream : NSObject
- (instancetype)initWithFilter:(SCContentFilter *)f configuration:(SCStreamConfiguration *)c delegate:(id)d;
- (BOOL)addStreamOutput:(id)o type:(long)t sampleHandlerQueue:(dispatch_queue_t)q error:(NSError **)e;
- (void)startCaptureWithCompletionHandler:(void (^)(NSError *))h;
- (void)stopCaptureWithCompletionHandler:(void (^)(NSError *))h;
@end
#endif
