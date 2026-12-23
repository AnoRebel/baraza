//go:build darwin

// Remote control's way into macOS: Quartz events for input, and a Carbon
// hotkey for the key that takes control back. See inject_darwin.go.

#include <ApplicationServices/ApplicationServices.h>
#include <Carbon/Carbon.h>
#include <dispatch/dispatch.h>

extern void barazaRevokeKeyPressed(void);

int barazaTrusted(void) { return AXIsProcessTrusted() ? 1 : 0; }

void barazaMouse(int type, int button, double x, double y) {
  CGEventRef event = CGEventCreateMouseEvent(NULL, (CGEventType)type, CGPointMake(x, y), (CGMouseButton)button);
  if (!event) return;
  CGEventPost(kCGHIDEventTap, event);
  CFRelease(event);
}

void barazaWhere(double *x, double *y) {
  CGEventRef event = CGEventCreate(NULL);
  CGPoint point = event ? CGEventGetLocation(event) : CGPointZero;
  if (event) CFRelease(event);
  *x = point.x;
  *y = point.y;
}

void barazaWheel(int dy, int dx) {
  CGEventRef event = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 2, dy, dx);
  if (!event) return;
  CGEventPost(kCGHIDEventTap, event);
  CFRelease(event);
}

void barazaKey(int code, int down, unsigned long long flags) {
  CGEventRef event = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)code, down ? true : false);
  if (!event) return;
  CGEventSetFlags(event, (CGEventFlags)flags);
  CGEventPost(kCGHIDEventTap, event);
  CFRelease(event);
}

static EventHotKeyRef barazaHotKey;
static EventHandlerRef barazaHandler;

static OSStatus barazaOnHotKey(EventHandlerCallRef next, EventRef event, void *data) {
  barazaRevokeKeyPressed();
  return noErr;
}

// Control-Option-Command-Escape, registered on the main thread, where Carbon
// delivers application events.
void barazaWatch(void) {
  dispatch_async(dispatch_get_main_queue(), ^{
    EventTypeSpec spec = {kEventClassKeyboard, kEventHotKeyPressed};
    if (InstallApplicationEventHandler(&barazaOnHotKey, 1, &spec, NULL, &barazaHandler) != noErr) return;
    EventHotKeyID id = {'bzrk', 1};
    if (RegisterEventHotKey(kVK_Escape, cmdKey | optionKey | controlKey, id, GetApplicationEventTarget(), 0,
                            &barazaHotKey) != noErr) {
      RemoveEventHandler(barazaHandler);
      barazaHandler = NULL;
    }
  });
}

void barazaUnwatch(void) {
  dispatch_async(dispatch_get_main_queue(), ^{
    if (barazaHotKey) UnregisterEventHotKey(barazaHotKey);
    if (barazaHandler) RemoveEventHandler(barazaHandler);
    barazaHotKey = NULL;
    barazaHandler = NULL;
  });
}
