import { useEffect, useState } from 'react';
import { Tree } from 'react-arborist';
import FileIcon from './FileIcon';

import styles from "./Documents.module.scss"

const ROW_HEIGHT = 36;

// fitRows: as tall as the visible rows, so the tree scrolls with the page
const DocumentTree = ({ selection, onSelect, treeRef, term, entries, height = 700, fitRows = false }) => {
  const [toggleCount, setToggleCount] = useState(0);
  const [rowCount, setRowCount] = useState(0);

  // The tree calls onToggle when a folder opens or closes
  useEffect(() => {
    setRowCount(treeRef.current?.visibleNodes?.length ?? 0);
  }, [treeRef, entries, term, toggleCount]);

  const onTreeSelect = (sel) => {
    if (sel.length > 0) {
      const node = sel[0];
      onSelect(node);
    }
  }

  function Node({ node, style, dragHandle }) {
    return (
      <div
        style={style}
        ref={dragHandle}
        className={ node.isSelected ? styles.selected : ""}
        onClick={() => node.isInternal && node.toggle()}
      >
        <div className={itemClassName(node.data)}>
          <FileIcon file={node.data} />
          {node.data.name}
        </div>
      </div>
    );
  }

  function Cursor({ top, left }) {
    return <div style={{ top, left }}></div>;
  }

  const itemClassName = (item) => {
    if (item.isFolder) return "treeitem-nodename is-folder";
    return "treeitem-nodename";
  }

  if (entries && !entries.length) {
    return <div>No documents</div>;
  }
  return (
    <div>
      <Tree
        ref={(arg) => {
          if (treeRef.current == null) {
            if (arg) treeRef.current = arg
          }

          return treeRef.current
        }}
        data={entries}
        selection={selection?.id}
        rowHeight={ROW_HEIGHT}
        indent={36}
        width="100%"
        height={fitRows ? rowCount * ROW_HEIGHT : height}
        onToggle={() => setToggleCount((n) => n + 1)}
        renderCursor={Cursor}
        searchTerm={term}
        onSelect={onTreeSelect}
        className="documents-tree"
        disableEdit={true}
        disableDrag={true}
        disableDrop={true}
        openByDefault={false}
        initialOpenState={{ root: true }}
      >
        {Node}
      </Tree>
    </div>
  )
}
export default DocumentTree;
