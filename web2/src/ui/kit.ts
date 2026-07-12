// The v2 ui-kit barrel (FRONTEND-V2-DESIGN.md §5-W1). One import surface for every
// hub lane: `import { Table, LineChart, CommandPalette, ... } from '../ui/kit.js'`.
// Each primitive lazy-loads its own CSS chunk on mount (ui/kitcss.ts), so importing
// the barrel costs nothing on first paint until a component actually renders.

export { Table } from './table.js';
export type { Column, TableProps, TableState } from './table.js';

export { Sparkline, LineChart, StackedBars, Pareto, niceTicks } from './chart.js';
export type { SparklineProps, LineChartProps, LineSeries, StackedBarsProps, StackGroup, ParetoProps, ParetoItem } from './chart.js';

export { StatInstrument } from './stat.js';
export type { StatInstrumentProps, StatDelta } from './stat.js';

export { CommandPalette, registerCommands, openPalette, paletteOpen } from './palette.js';
export type { Command } from './palette.js';

export {
  ToastHost, pushToast, dismissToast,
  NotificationBell, NotificationCenter, pushNotification, markRead, markAllRead, openNotifications, unreadCount,
} from './toast.js';
export type { Toast, Tone, Notification, NotifKind } from './toast.js';

export { Drawer } from './drawer.js';
export type { DrawerProps } from './drawer.js';

export { Tabs } from './tabs.js';
export type { TabItem, TabsProps } from './tabs.js';

export { SegmentedControl } from './segmented.js';
export type { SegmentedOption, SegmentedControlProps } from './segmented.js';

export { Combobox } from './combobox.js';
export type { Option, ComboboxProps } from './combobox.js';

export { DatePicker, RangePicker } from './datepicker.js';
export type { DatePickerProps, RangePickerProps, DateTimeValue, DateRange } from './datepicker.js';

export { ProvenancePopover } from './provenance.js';
export type { ProvenancePopoverProps, Provenance } from './provenance.js';

export { EmptyState } from './emptystate.js';
export type { EmptyStateProps } from './emptystate.js';
