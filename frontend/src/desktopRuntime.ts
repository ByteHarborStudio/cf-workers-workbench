type DesktopRuntime = {
  EventsOn(name: string, listener: (...data: unknown[]) => void): () => void;
  ClipboardSetText(text: string): Promise<boolean>;
};

export function desktopRuntime(): DesktopRuntime | undefined {
  return (window as Window & { runtime?: DesktopRuntime }).runtime;
}
