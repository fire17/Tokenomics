// The app-wide overlay + trigger mount. Rendered ONCE by the shell so every hub
// gets: the ⌘K CommandPalette, the toast host, the NotificationCenter drawer, the
// baseline global commands, and the notification triggers. Hubs no longer mount
// their own ToastHost (the shell owns the single instance — no duplicate stacks).
import { useEffect } from 'preact/hooks';
import { CommandPalette, ToastHost, NotificationCenter, registerCommands } from '../ui/kit.js';
import { buildGlobalCommands } from './commands.js';
import { useChromeNotifications } from './notifications.js';

export function ChromeOverlays() {
  useEffect(() => registerCommands(buildGlobalCommands()), []);
  useChromeNotifications();
  return (
    <>
      <CommandPalette />
      <ToastHost />
      <NotificationCenter />
    </>
  );
}
