// Package macui draws the pieces of the menu that menu text cannot: SF Symbol
// icons, registered under names that NSImage imageNamed: finds, and the
// progress bar, rendered with CoreGraphics and CoreText to match the system's
// look.
package macui

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework CoreGraphics -framework ImageIO -framework CoreServices
#import <AppKit/AppKit.h>
#import <ImageIO/ImageIO.h>
#include <stdlib.h>

// registerSymbol makes an SF Symbol available to imageNamed: as name, as a
// template image so menus tint it for light and dark mode.
static int registerSymbol(const char *name, const char *symbol, double points, int bold) {
	@autoreleasepool {
		NSImage *img = [NSImage imageWithSystemSymbolName:[NSString stringWithUTF8String:symbol]
		                         accessibilityDescription:nil];
		if (img == nil) {
			return 0;
		}
		NSImageSymbolConfiguration *cfg = [NSImageSymbolConfiguration
			configurationWithPointSize:points
			                    weight:(bold ? NSFontWeightSemibold : NSFontWeightRegular)];
		img = [img imageWithSymbolConfiguration:cfg];
		img.template = YES;
		[img setName:[NSString stringWithUTF8String:name]];
		return 1;
	}
}

// isDark reports whether the status item's menu is drawn dark. That follows
// the menu bar, whose appearance tracks the wallpaper, not the system-wide
// setting, so a light wallpaper gives light menus even in dark mode. AppKit
// is read on the main thread only; elsewhere the last answer stands.
static int isDark(void) {
	static int dark = -1;
	@autoreleasepool {
		if (dark < 0 || [NSThread isMainThread]) {
			NSAppearance *app = nil;
			if ([NSThread isMainThread]) {
				for (NSWindow *w in [NSApp windows]) {
					if ([NSStringFromClass([w class]) containsString:@"StatusBarWindow"]) {
						app = w.contentView.effectiveAppearance;
						break;
					}
				}
			}
			if (app != nil) {
				NSAppearanceName name = [app bestMatchFromAppearancesWithNames:@[ NSAppearanceNameAqua, NSAppearanceNameDarkAqua ]];
				dark = [name isEqualToString:NSAppearanceNameDarkAqua];
			} else if (dark < 0) {
				NSString *style = [[NSUserDefaults standardUserDefaults] stringForKey:@"AppleInterfaceStyle"];
				dark = [style caseInsensitiveCompare:@"dark"] == NSOrderedSame;
			}
		}
		return dark;
	}
}

// renderProgress draws a capsule track filled to frac, with the elapsed time
// under its left end and the remaining time under its right end, at 2x, and
// returns it as PNG data. A hover in [0, 1] adds a knob there.
static CFDataRef renderProgress(double widthPt, double frac, double hover, const char *left, const char *right, int dark) {
	@autoreleasepool {
		const CGFloat scale = 2, heightPt = 26, barH = 4, knob = 10;
		size_t w = (size_t)(widthPt * scale), h = (size_t)(heightPt * scale);
		CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
		CGContextRef ctx = CGBitmapContextCreate(NULL, w, h, 8, 0, cs, kCGImageAlphaPremultipliedLast);
		CGColorSpaceRelease(cs);
		if (ctx == NULL) {
			return NULL;
		}
		CGContextScaleCTM(ctx, scale, scale);

		CGFloat ink = dark ? 1 : 0;
		CGRect track = CGRectMake(0.5, heightPt - knob / 2 - barH / 2 - 0.5, widthPt - 1, barH);
		CGPathRef capsule = CGPathCreateWithRoundedRect(track, barH / 2, barH / 2, NULL);
		CGContextAddPath(ctx, capsule);
		CGContextSetRGBFillColor(ctx, ink, ink, ink, dark ? 0.18 : 0.12);
		CGContextFillPath(ctx);
		if (frac > 0) {
			CGContextSaveGState(ctx);
			CGContextAddPath(ctx, capsule);
			CGContextClip(ctx);
			CGContextSetRGBFillColor(ctx, ink, ink, ink, dark ? 0.82 : 0.62);
			CGContextFillRect(ctx, CGRectMake(track.origin.x, track.origin.y, track.size.width * frac, barH));
			CGContextRestoreGState(ctx);
		}
		CGPathRelease(capsule);
		if (hover >= 0) {
			// Kept whole at the ends rather than centred on them.
			CGFloat x = MIN(MAX(track.origin.x + track.size.width * hover, knob / 2), widthPt - knob / 2);
			CGFloat y = CGRectGetMidY(track);
			CGContextSetRGBFillColor(ctx, ink, ink, ink, dark ? 0.95 : 0.75);
			CGContextFillEllipseInRect(ctx, CGRectMake(x - knob / 2, y - knob / 2, knob, knob));
		}

		NSGraphicsContext *g = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:NO];
		[NSGraphicsContext saveGraphicsState];
		[NSGraphicsContext setCurrentContext:g];
		NSDictionary *attrs = @{
			NSFontAttributeName : [NSFont monospacedDigitSystemFontOfSize:10 weight:NSFontWeightMedium],
			NSForegroundColorAttributeName : [NSColor colorWithWhite:ink alpha:(dark ? 0.55 : 0.5)],
		};
		NSString *l = [NSString stringWithUTF8String:left];
		NSString *r = [NSString stringWithUTF8String:right];
		[l drawAtPoint:NSMakePoint(0, 0) withAttributes:attrs];
		NSSize rs = [r sizeWithAttributes:attrs];
		[r drawAtPoint:NSMakePoint(widthPt - rs.width, 0) withAttributes:attrs];
		[NSGraphicsContext restoreGraphicsState];

		CGImageRef img = CGBitmapContextCreateImage(ctx);
		CGContextRelease(ctx);
		CFMutableDataRef data = CFDataCreateMutable(NULL, 0);
		CGImageDestinationRef dst = CGImageDestinationCreateWithData(data, CFSTR("public.png"), 1, NULL);
		NSDictionary *props = @{(id)kCGImagePropertyDPIWidth : @144, (id)kCGImagePropertyDPIHeight : @144};
		CGImageDestinationAddImage(dst, img, (__bridge CFDictionaryRef)props);
		bool ok = CGImageDestinationFinalize(dst);
		CFRelease(dst);
		CGImageRelease(img);
		if (!ok) {
			CFRelease(data);
			return NULL;
		}
		return data;
	}
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

// Symbol registers an SF Symbol as a template image named name, for menu row
// icons and the menu bar. It reports whether the symbol exists on this system.
func Symbol(name, symbol string, points float64, bold bool) bool {
	cn, cs := C.CString(name), C.CString(symbol)
	defer C.free(unsafe.Pointer(cn))
	defer C.free(unsafe.Pointer(cs))
	b := C.int(0)
	if bold {
		b = 1
	}
	return C.registerSymbol(cn, cs, C.double(points), b) != 0
}

// Dark reports whether the menu is drawn in dark mode.
func Dark() bool { return C.isDark() != 0 }

// Progress renders a progress bar width points wide, filled to frac, with the
// left and right labels under its ends, as PNG data. A hover in [0, 1] draws
// a knob there; pass a negative one for none.
func Progress(width int, frac, hover float64, left, right string, dark bool) ([]byte, error) {
	cl, cr := C.CString(left), C.CString(right)
	defer C.free(unsafe.Pointer(cl))
	defer C.free(unsafe.Pointer(cr))
	d := C.int(0)
	if dark {
		d = 1
	}
	if hover >= 0 {
		hover = min(1, hover)
	}
	data := C.renderProgress(C.double(width), C.double(min(1, max(0, frac))), C.double(hover), cl, cr, d)
	if data == 0 {
		return nil, errors.New("macui: cannot render the progress bar")
	}
	defer C.CFRelease(C.CFTypeRef(data))
	return C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(C.CFDataGetLength(data))), nil
}
