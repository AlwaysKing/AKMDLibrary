import { createReactInlineContentSpec } from '@blocknote/react';

const CheckIcon = () => (
  <svg viewBox="0 0 12 12" aria-hidden="true">
    <path d="M2.5 6.2 5 8.7l4.5-4.9" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

export const InlineCheckboxSpec = createReactInlineContentSpec({
  type: 'inlineCheckbox',
  content: 'none',
  propSchema: {
    checked: {
      default: false,
    },
  },
}, {
  render: ({ inlineContent, updateInlineContent, editor, contentRef }) => {
    const checked = Boolean(inlineContent.props.checked);
    const editable = editor.isEditable;
    return (
      <span
        className={`ak-inline-checkbox${checked ? ' is-checked' : ''}${editable ? '' : ' is-readonly'}`}
        role="checkbox"
        aria-checked={checked}
        aria-label={checked ? '取消勾选' : '勾选'}
        contentEditable={false}
        tabIndex={editable ? 0 : -1}
        title={checked ? '取消勾选' : '勾选'}
        onMouseDown={(event) => {
          event.preventDefault();
          event.stopPropagation();
        }}
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
          if (!editable) return;
          updateInlineContent({
            type: 'inlineCheckbox',
            props: { checked: !checked },
          });
        }}
        onKeyDown={(event) => {
          if (!editable || (event.key !== ' ' && event.key !== 'Enter')) return;
          event.preventDefault();
          event.stopPropagation();
          updateInlineContent({
            type: 'inlineCheckbox',
            props: { checked: !checked },
          });
        }}
      >
        <span className="ak-inline-checkbox-visual">
          {checked && <CheckIcon />}
        </span>
        <span ref={contentRef} className="ak-inline-checkbox-content" />
      </span>
    );
  },
});
