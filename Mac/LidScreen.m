#import "HostBridge.h"

// Optional CoreGraphics interfaces on macOS. No link-time dependency on the
// private classes. Failure leaves all existing system displays untouched.
@protocol SharkDisplayDescription
@property(nonatomic, strong) NSString *name;
@property(nonatomic, strong) id queue;
@property(nonatomic) unsigned int maxPixelsWide, maxPixelsHigh, vendorID, productID, serialNum;
@property(nonatomic) CGSize sizeInMillimeters;
@property(nonatomic) CGPoint redPrimary, greenPrimary, bluePrimary, whitePoint;
@end
@protocol SharkDisplayMode
- (id)initWithWidth:(unsigned int)width height:(unsigned int)height refreshRate:(double)hz;
@end
@protocol SharkDisplaySettings
@property(nonatomic, strong) NSArray *modes;
@property(nonatomic) unsigned int hiDPI;
@end
@protocol SharkDisplay
- (id)initWithDescriptor:(id)descriptor;
- (BOOL)applySettings:(id)settings;
@property(nonatomic, readonly) unsigned int displayID;
@end

NSObject *SharkLidScreenCreate(CGDirectDisplayID *identifier) {
    *identifier = kCGNullDirectDisplay;
    @try {
        Class screen = NSClassFromString(@"CGVirtualDisplay");
        Class mode = NSClassFromString(@"CGVirtualDisplayMode");
        id<SharkDisplayDescription> desc = [NSClassFromString(@"CGVirtualDisplayDescriptor") new];
        id<SharkDisplaySettings> config = [NSClassFromString(@"CGVirtualDisplaySettings") new];
        if (!screen || !mode || !desc || !config) return nil;
        desc.name = @"Sharkode Remote";
        desc.queue = dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0);
        desc.vendorID = 0x534B;
        desc.productID = 0x1001;
        desc.serialNum = 0x534B0001;
        desc.maxPixelsWide = 1920;
        desc.maxPixelsHigh = 1080;
        desc.sizeInMillimeters = CGSizeMake(480,270);
        desc.redPrimary = CGPointMake(.64,.33);
        desc.greenPrimary = CGPointMake(.30,.60);
        desc.bluePrimary = CGPointMake(.15,.06);
        desc.whitePoint = CGPointMake(.3127,.3290);
        id<SharkDisplay> display = [(id<SharkDisplay>)[screen alloc] initWithDescriptor:desc];
        id resolution = [(id<SharkDisplayMode>)[mode alloc] initWithWidth:1920 height:1080 refreshRate:60.0];
        if (!display || !resolution) return nil;
        config.hiDPI = 0;
        config.modes = @[resolution];
        if (![display applySettings:config] || !display.displayID) return nil;
        *identifier = display.displayID;
        return (NSObject *)display;
    } @catch (NSException *exception) {
        return nil;
    }
}
