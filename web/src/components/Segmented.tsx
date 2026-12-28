type Props<T extends string> = { options: [value: T, label: string, title?: string][]; value: T; onChange: (value: T) => void };

export function Segmented<T extends string>(props: Props<T>) {
  return (
    <div className="segmented segmented-fill">
      {props.options.map(([value, label, title]) => (
        <button key={value} title={title} aria-pressed={props.value === value} onClick={() => props.onChange(value)}>
          {label}
        </button>
      ))}
    </div>
  );
}
