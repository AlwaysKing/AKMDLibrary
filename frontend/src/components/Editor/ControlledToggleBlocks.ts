import { defaultBlockSpecs, createToggleWrapper, wrapInBlockStructure } from '@blocknote/core';
import { getToggleExpanded, setToggleExpanded } from './toggleStateStore';

/**
 * 受控 toggle 块：展开/折叠状态存放在用户级旁路 store 中，不进入 BlockNote
 * 文档，也不进入 Markdown。block.id 作为服务端状态 key。
 *
 * 覆盖 defaultBlockSpecs 的 heading / toggleListItem，其余行为保持原样：
 * - render 仍用 BlockNote 的 createToggleWrapper（DOM 结构、CSS、data-show-children
 *   属性完全不变），只替换 toggledState 的读写来源。
 */
function createSideChannelToggledState(editor: any) {
  return {
    get: (block: any) => getToggleExpanded(editor, block.id),
    set: (block: any, isToggled: boolean) => {
      setToggleExpanded(editor, block.id, isToggled);
    },
  };
}

const defaultHeadingSpec: any = defaultBlockSpecs.heading as any;
const defaultToggleListItemSpec: any = defaultBlockSpecs.toggleListItem as any;

// 折叠标题：展开状态跟随用户级旁路 store
export const ControlledHeadingBlockSpec: any = {
  ...defaultHeadingSpec,
  implementation: {
    ...defaultHeadingSpec.implementation,
    render(block: any, editor: any) {
      const dom = document.createElement(`h${block.props.level}`);
      const toggleWrapper = createToggleWrapper(block, editor, dom, createSideChannelToggledState(editor));
      // 默认实现的 render 由 createBlockSpec 工厂用 wrapInBlockStructure 包上
      // .bn-block-content（携带 data-content-type / data-level 等属性），heading
      // 字号与折叠隐藏 children 的 CSS 都依赖这一层，覆盖 render 时必须补上。
      return wrapInBlockStructure(
        { ...toggleWrapper, contentDOM: dom },
        'heading',
        block.props,
        defaultHeadingSpec.config.propSchema,
        false,
        (this as any).blockContentDOMAttributes,
      );
    },
  },
};

// 折叠列表：同上
export const ControlledToggleListItemBlockSpec: any = {
  ...defaultToggleListItemSpec,
  implementation: {
    ...defaultToggleListItemSpec.implementation,
    render(block: any, editor: any) {
      const paragraphEl = document.createElement('p');
      const toggleWrapper = createToggleWrapper(block, editor, paragraphEl, createSideChannelToggledState(editor));
      return wrapInBlockStructure(
        { ...toggleWrapper, contentDOM: paragraphEl },
        'toggleListItem',
        block.props,
        defaultToggleListItemSpec.config.propSchema,
        false,
        (this as any).blockContentDOMAttributes,
      );
    },
  },
};
