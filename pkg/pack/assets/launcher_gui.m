// SPDX-License-Identifier: GPL-2.0-or-later
// NPS5 Launcher: lists the titles built with `nps5 build` (one title.json per
// ~/Library/Application Support/nativeps5/<titleId>/, or $NPS5_HOME/<titleId>/; on an exFAT/FAT/NTFS/SMB home also
// <titleId>/ inside each nps5-<titleId>.sparsebundle, mounted here) with their icon and a Play button.
#import <Cocoa/Cocoa.h>

#include "imgmount.h"

@interface AppDel : NSObject <NSApplicationDelegate>
@property(strong) NSWindow *win;
@property(strong) NSStackView *list;
@property(strong) NSMutableDictionary<NSString *, NSString *> *mounts; // image -> mount point
@property(strong) NSMutableSet<NSString *> *pending; // images being mounted on the queue
@property(strong) dispatch_queue_t queue; // mounts run here, never on the main thread (the window stays responsive)
@end

@implementation AppDel
- (NSString *)root {
  const char *h = getenv("NPS5_HOME");
  if (h && *h) return @(h);
  return [NSHomeDirectory() stringByAppendingPathComponent:@"Library/Application Support/nativeps5"];
}
- (void)play:(NSButton *)b {
  NSURL *u = [NSURL fileURLWithPath:b.identifier];
  NSWorkspaceOpenConfiguration *c = [NSWorkspaceOpenConfiguration configuration];
  c.createsNewApplicationInstance = YES;
  [[NSWorkspace sharedWorkspace] openApplicationAtURL:u configuration:c completionHandler:nil];
}
// mount mounts image on the queue (nps5_attach_cached: a failure is not retried until Reload) and refreshes the list
// when it worked.
- (void)mount:(NSString *)image {
    if ([self.pending containsObject:image]) return;
    [self.pending addObject:image];
    dispatch_async(self.queue, ^{
      char m[2048];
      int rc = nps5_attach_cached(image.fileSystemRepresentation, m, sizeof m);
      NSString *mnt = rc ? nil : @(m);
      dispatch_async(dispatch_get_main_queue(), ^{
        [self.pending removeObject:image];
        if (mnt) {
            self.mounts[image] = mnt;
            [self reload:nil];
        }
      });
    });
}
// forget: Reload button, mount failures are tried again.
- (void)forget:(id)sender {
    dispatch_async(self.queue, ^{
      nps5_attach_cache_reset();
    });
    [self.mounts removeAllObjects];
    [self reload:nil];
}
// newer: RFC 3339 time a is later than b (text order when one does not parse).
static BOOL newer(NSString *a, NSString *b) {
    if (![a isKindOfClass:[NSString class]]) return NO;
    if (![b isKindOfClass:[NSString class]]) return YES;
    NSISO8601DateFormatter *f = [NSISO8601DateFormatter new];
    NSDate *da = [f dateFromString:a], *db = [f dateFromString:b];
    if (da && db) return [da compare:db] == NSOrderedDescending;
    return [a compare:b] == NSOrderedDescending;
}
- (void)reload:(id)sender {
  for (NSView *v in [self.list.arrangedSubviews copy]) { [self.list removeArrangedSubview:v]; [v removeFromSuperview]; }
  NSFileManager *fm = [NSFileManager defaultManager];
  NSArray *ents = [[fm contentsOfDirectoryAtPath:[self root] error:nil] sortedArrayUsingSelector:@selector(compare:)];
  // title id -> its record; a title found twice (plain folder and disk image) keeps the newest build
  NSMutableDictionary<NSString *, NSDictionary *> *recs = [NSMutableDictionary dictionary];
  void (^take)(NSString *, NSString *) = ^(NSString *tid, NSString *dir) {
    NSData *d = [NSData dataWithContentsOfFile:[dir stringByAppendingPathComponent:@"title.json"]];
    NSDictionary *t = d ? [NSJSONSerialization JSONObjectWithData:d options:0 error:nil] : nil;
    if (![t isKindOfClass:[NSDictionary class]] || ![t[@"app"] isKindOfClass:[NSString class]]) return;
    NSDictionary *old = recs[tid];
    if (!old || newer(t[@"built"], old[@"built"])) recs[tid] = t;
  };
  BOOL images = nps5_image_on() && nps5_foreign_fs([self root].fileSystemRepresentation);
  if (!self.queue) {
      self.queue = dispatch_queue_create("nps5.mount", DISPATCH_QUEUE_SERIAL);
      self.mounts = [NSMutableDictionary dictionary];
      self.pending = [NSMutableSet set];
  }
  NSButton *again = [NSButton buttonWithTitle:@"Reload" target:self action:@selector(forget:)];
  [self.list addArrangedSubview:again];
  for (NSString *e in ents) {
      if ([e hasPrefix:@"nps5-"] && [e hasSuffix:@".sparsebundle"]) {
          if (!images) continue;
          NSString *tid = [[e substringFromIndex:5] stringByDeletingPathExtension];
          NSString *image = [[self root] stringByAppendingPathComponent:e];
          NSString *mnt = self.mounts[image];
          if (mnt && [fm fileExistsAtPath:mnt])
              take(tid, [mnt stringByAppendingPathComponent:tid]);
          else
              [self mount:image]; // listed when the mount is done
      } else {
          take(e, [[self root] stringByAppendingPathComponent:e]);
      }
  }
  int n = 0;
  for (NSString *tid in [recs.allKeys sortedArrayUsingSelector:@selector(compare:)]) {
      NSDictionary *t = recs[tid];
      NSString *app = t[@"app"];
      if (![fm fileExistsAtPath:app]) continue;
      NSImageView *icon = [NSImageView imageViewWithImage:[[NSWorkspace sharedWorkspace] iconForFile:app]];
      [icon.widthAnchor constraintEqualToConstant:48].active = YES;
      [icon.heightAnchor constraintEqualToConstant:48].active = YES;
      NSTextField *name =
          [NSTextField labelWithString:[NSString stringWithFormat:@"%@  (%@, %@)", t[@"name"], tid, t[@"version"]]];
      name.font = [NSFont systemFontOfSize:14 weight:NSFontWeightMedium];
      [name setContentHuggingPriority:1 forOrientation:NSLayoutConstraintOrientationHorizontal];
      NSButton *play = [NSButton buttonWithTitle:@"Play" target:self action:@selector(play:)];
      play.identifier = app;
      NSStackView *row = [NSStackView stackViewWithViews:@[ icon, name, play ]];
      row.spacing = 12;
      row.alignment = NSLayoutAttributeCenterY;
      [self.list addArrangedSubview:row];
      [row.widthAnchor constraintEqualToAnchor:self.list.widthAnchor].active = YES;
      n++;
  }
  if (!n) [self.list addArrangedSubview:[NSTextField labelWithString:@"No titles built yet. Run: nps5 build <title dir>"]];
}
- (void)applicationDidFinishLaunching:(NSNotification *)note {
  self.win = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 520, 420)
                                         styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskResizable | NSWindowStyleMaskMiniaturizable
                                           backing:NSBackingStoreBuffered defer:NO];
  self.win.title = @"NPS5 Games";
  self.list = [[NSStackView alloc] init];
  self.list.orientation = NSUserInterfaceLayoutOrientationVertical;
  self.list.alignment = NSLayoutAttributeLeading;
  self.list.spacing = 10;
  self.list.edgeInsets = NSEdgeInsetsMake(14, 14, 14, 14);
  NSScrollView *sv = [[NSScrollView alloc] initWithFrame:NSMakeRect(0, 0, 520, 420)];
  sv.hasVerticalScroller = YES;
  sv.documentView = self.list;
  self.list.translatesAutoresizingMaskIntoConstraints = NO;
  [self.list.widthAnchor constraintEqualToAnchor:sv.contentView.widthAnchor].active = YES;
  [self.list.topAnchor constraintEqualToAnchor:sv.contentView.topAnchor].active = YES;
  self.win.contentView = sv;
  [self reload:nil];
  [self.win center];
  [self.win makeKeyAndOrderFront:nil];
  [NSApp activateIgnoringOtherApps:YES];
}
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)a { return YES; }
- (void)applicationDidBecomeActive:(NSNotification *)n { if (self.list) [self reload:nil]; }
@end

int main(void) {
  @autoreleasepool {
    NSApplication *app = [NSApplication sharedApplication];
    [app setActivationPolicy:NSApplicationActivationPolicyRegular];
    AppDel *d = [AppDel new];
    app.delegate = d;
    [app run];
  }
  return 0;
}
