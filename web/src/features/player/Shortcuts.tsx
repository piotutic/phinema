/** The shortcut sheet, opened with "?". */
export function Shortcuts({ skip }: { skip: number }) {
  const rows: [string, string][] = [
    ["Space or K", "Play or pause"],
    ["← →", `Back or forward ${skip} s`],
    ["↑ ↓", "Volume (on a TV remote: show the controls)"],
    ["M", "Mute"],
    ["F", "Fullscreen"],
    ["C", "Subtitles on or off"],
    ["N / P", "Next or previous episode"],
    ["< >", "Slower or faster"],
    ["0 – 9", "Jump to 0% to 90%"],
    ["Home / End", "Jump to the start or the end"],
    ["Enter", "Show the controls; on the seek bar, go to the marked time"],
    ["Esc or Back", "Close a menu, hide the controls, leave"],
  ];
  return (
    <dl className="shortcuts">
      {rows.map(([k, what]) => (
        <div key={k}>
          <dt>
            <kbd>{k}</kbd>
          </dt>
          <dd>{what}</dd>
        </div>
      ))}
    </dl>
  );
}
