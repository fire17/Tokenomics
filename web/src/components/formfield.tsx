// FormField — the one labeled form-control primitive (A4 R1-3). A real <label>
// bound to the control by `id`, an optional help line, and an inline error slot;
// the placeholder is a supplement, never the label. Wires aria-invalid +
// aria-describedby (error, then help) + aria-required so a screen reader gets
// the full picture, and a focus-visible ring (styles.css `.field-control`).
// `multiline` swaps the <input> for a <textarea> (the configs raw-JSON editor,
// the detail chat compose). Any extra input/textarea attributes pass straight
// through. Additive only — views adopt this in B4, nothing is retrofitted here.
import type { JSX } from 'preact';

type FieldProps = {
  id: string;
  label: string;
  help?: string;
  error?: string;
  multiline?: boolean;
} & Omit<JSX.HTMLAttributes<HTMLInputElement & HTMLTextAreaElement>, 'id' | 'label'>;

export function FormField(props: FieldProps) {
  const { id, label, help, error, multiline, required, class: cls, ...control } = props;

  const helpId = help ? `${id}-help` : undefined;
  const errId = error ? `${id}-error` : undefined;
  // Error is announced before help (most urgent first) when both are present.
  const describedBy = [errId, helpId].filter(Boolean).join(' ') || undefined;

  const wiring = {
    id,
    required,
    'aria-invalid': error ? true : undefined,
    'aria-describedby': describedBy,
    'aria-required': required ? true : undefined,
    class: 'field-control' + (cls ? ' ' + String(cls) : ''),
  };

  return (
    <div class={'field' + (error ? ' field-invalid' : '')} data-field={id}>
      <label class="field-label" for={id}>
        {label}
        {required && (
          <span class="field-req" aria-hidden="true">
            {' '}*
          </span>
        )}
      </label>
      {multiline ? (
        <textarea {...(control as JSX.HTMLAttributes<HTMLTextAreaElement>)} {...wiring} />
      ) : (
        <input {...(control as JSX.HTMLAttributes<HTMLInputElement>)} {...wiring} />
      )}
      {help && (
        <p class="field-help" id={helpId}>
          {help}
        </p>
      )}
      {error && (
        <p class="field-error" id={errId} role="alert">
          {error}
        </p>
      )}
    </div>
  );
}
