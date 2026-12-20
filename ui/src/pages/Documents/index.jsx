import DocumentTree from "./Tree";
import apiservice from "../../services/api.service"
import { useEffect, useRef, useState } from "react";
import { useParams, useHistory, useLocation } from "react-router-dom";
import { Container, Row, Col } from "react-bootstrap";
import File from "./File";
import Folder from "./Folder";
import Navbar from 'react-bootstrap/Navbar';
import { BsSearch } from "react-icons/bs";
import Form from 'react-bootstrap/Form';
import Button from 'react-bootstrap/Button';
import InputGroup from 'react-bootstrap/InputGroup';
import { toast } from "react-toastify";
import { useAuthState } from "../../common/useAuthContext";
import useMediaQuery from "../../hooks/useMediaQuery";
import useScrollRestoration from "../../hooks/useScrollRestoration";

import styles from "./Documents.module.scss";

export default function DocumentList() {
  const [selected, setSelected] = useState(null);
  const [term, setTerm] = useState("");
  const [showSearch, setShowSearch] = useState(false);
  const [counter, setCounter] = useState(0);
  const [entries, setEntries] = useState([])
  const [treeHeight, setTreeHeight] = useState(700);

  const { itemId } = useParams();
  const history = useHistory();
  const location = useLocation();
  // Below Bootstrap's md breakpoint, where the two columns would stack
  const narrow = useMediaQuery("(max-width: 767.98px)");
  const { state: { user } } = useAuthState();

  const treeRef = useRef(null);
  const treeContainerRef = useRef(null);
  const lastSelectedId = useRef(null);
  const [viewerColumn, setViewerColumn] = useState(null);

  useEffect(() => {
    lastSelectedId.current = selected?.id || null;
  }, [selected]);

  useEffect(() => {
    if (lastSelectedId.current && treeRef.current && typeof treeRef.current.get === 'function') {
      const node = treeRef.current.get(lastSelectedId.current);
      if (node && node !== selected) {
        setSelected(node);
      }
    }
  }, [entries]);

  // select from tree. node must extend NodeApi from react-arborist
  // Selecting doesn't toggle folders (Tree does that on click): the tree
  // reports our selection back, which toggled a folder twice.
  const onTreeSelect = (node) => {
    setSelected(node);

    // Update URL with selected item ID
    if (node && node.id) {
      // Don't add My Files to the URL, keep it as /documents
      const path = node.id === 'root' ? '/documents' : `/documents/${node.id}`;
      if (path !== location.pathname) {
        history.push(path);
      }
    }
  };

  // Select from the folder table or breadcrumb: also open a folder in the tree
  const onSelect = (node) => {
    // The breadcrumb starts at the tree's own (unnamed) root: go to My Files
    if (node?.id === '__REACT_ARBORIST_INTERNAL_ROOT__') {
      node = treeRef.current?.root?.children?.[0];
    }
    if (node && !node.isLeaf) {
      treeRef.current?.open?.(node.id);
    }
    onTreeSelect(node);
  };

  const onUpdate = () => {
    setCounter(prev => prev+1);
  };

  // No item in the address means My Files
  useEffect(() => {
    if (itemId || selected?.id === 'root') {
      return;
    }
    const myFiles = treeRef.current?.root?.children?.[0];
    if (myFiles) {
      setSelected(myFiles);
    }
  }, [entries, selected, itemId]);

  useEffect(() => {
    const resizeObserver = new ResizeObserver((event) => {
      setTreeHeight(event[0].contentBoxSize[0].blockSize);
    });

    if (treeContainerRef.current) {
      resizeObserver.observe(treeContainerRef.current);
    }

    return () => {
      resizeObserver.disconnect();
    };
  }, []);

	useEffect(() => {
		const loadDocs = async () => {
			const { Trash, Entries } = await apiservice.listDocument()

			const root = {
				id: "root",
				name: "My Files",
				isFolder: true,
				icon: "device",
				children: Entries,
			}
			const trash = {
				id: "trash",
				name: "Trash",
				isFolder: true,
				icon: "trash",
				children: Trash,
			}
			setEntries([root, trash]);
		}

		loadDocs().catch(e => toast.error(e));
	},[counter])

  // Helper function to recursively search for an item by ID in the tree
  // Returns both the item and its parent chain
  const findItemInEntries = (entries, targetId, parent = null) => {
    for (const entry of entries) {
      if (entry.id === targetId) {
        return { item: entry, parent };
      }
      if (entry.children && entry.children.length > 0) {
        const found = findItemInEntries(entry.children, targetId, entry);
        if (found) return found;
      }
    }
    return null;
  };

  // Helper to build parent chain for breadcrumb
  const buildParentChain = (parentItem) => {
    if (!parentItem) return null;

    const parentNode = {
      id: parentItem.id,
      data: parentItem,
      isLeaf: !parentItem.isFolder,
      isRoot: parentItem.id === 'root' || parentItem.id === 'trash',
      // Add a dummy toggle function for compatibility
      toggle: () => {},
    };

    // If this parent is not root/trash, try to find its parent
    if (parentItem.id !== 'root' && parentItem.id !== 'trash') {
      const grandparentResult = findItemInEntries(entries, parentItem.id);
      if (grandparentResult && grandparentResult.parent) {
        parentNode.parent = buildParentChain(grandparentResult.parent);
      }
    } else {
      // This is root or trash - add the internal react-arborist root above it
      parentNode.parent = {
        id: '__REACT_ARBORIST_INTERNAL_ROOT__',
        data: { id: '__REACT_ARBORIST_INTERNAL_ROOT__', name: '' },
        isLeaf: false,
        parent: null,
      };
    }

    return parentNode;
  };

  // Handle URL navigation: restore selection from URL parameter, also on back/forward
  useEffect(() => {
    // Only proceed if we have entries and an itemId that isn't selected yet
    if (!entries.length || !itemId || itemId === selected?.id) {
      return;
    }

    // Find the item in our data
    const result = findItemInEntries(entries, itemId);

    if (!result) {
      // Item doesn't exist in our data
      toast.warning(`Item not found, returning to root`);
      // Replace, so that back doesn't return to the missing item
      history.replace('/documents');
      return;
    }

    const { item: foundItem, parent: parentItem } = result;

    // Create a pseudo-node object that matches what onSelect expects
    // React-arborist wraps the data, so the node has both top-level properties
    // and a 'data' property containing the actual item
    const pseudoNode = {
      id: foundItem.id,
      data: foundItem,
      isLeaf: !foundItem.isFolder,
      children: (foundItem.children || []).map(child => ({
        id: child.id,
        data: child,
        isLeaf: !child.isFolder,
      })),
      parent: parentItem ? buildParentChain(parentItem) : null,
      isRoot: foundItem.id === 'root' || foundItem.id === 'trash',
    };

    // Set the selection directly
    setSelected(pseudoNode);
    if (!pseudoNode.isLeaf) {
      treeRef.current?.open?.(itemId);
    }

    // Try to open parent folders in the tree if possible
    if (treeRef.current && typeof treeRef.current.openParents === 'function') {
      // Give tree a moment to render, then open parents
      setTimeout(() => {
        if (treeRef.current && typeof treeRef.current.openParents === 'function') {
          treeRef.current.openParents(itemId);
        }
      }, 100);
    }
  }, [entries, itemId, selected]);

  // Phones show the list or the open file, not both; back returns to the list
  const fileOpen = !!itemId && !!selected?.isLeaf && selected.id === itemId;
  const showList = !narrow || !fileOpen;
  // On phones only while the address names it, so the file doesn't flash below the list on back
  const showFile = !!selected?.isLeaf && (!narrow || fileOpen);
  const colHeight = narrow ? "auto" : "100%";

  // Phones: the page scrolls as a whole; opening a file scrolls to the viewer
  useScrollRestoration({
    enabled: narrow,
    ready: selected?.id === (itemId || 'root'),
    target: fileOpen ? viewerColumn : null,
  });

  return (
    <Container fluid style={{height: narrow ? "auto" : "100%", display: "flex", flexDirection: "column", overflow: narrow ? "visible" : "hidden", padding: "25px 0 20px 0"}}>
        <Row style={{flex: "1 1 auto", minHeight: 0}}>
          <Col md={4} hidden={!showList} style={{display: "flex", flexDirection: "column", height: colHeight}}>
            <Navbar style={{flexShrink: 0}}>
              <div className={`${styles.stretch} ${styles.userid}`}>{user.UserID}</div>
              <Button variant="outline" onClick={() => { setShowSearch(!showSearch); setTerm("") }}><BsSearch/></Button>
            </Navbar>

            {showSearch && <div style={{flexShrink: 0}}>
              <InputGroup className="mb-3">
                <InputGroup.Text>
                  <BsSearch />
                </InputGroup.Text>

                <Form.Control autoFocus size="sm" type="text" value={term} onChange={(e) => { setTerm(e.currentTarget.value); }} />
              </InputGroup>
            </div>}

            <div ref={treeContainerRef} className={styles.treeContainer} style={{flex: "1 1 auto", minHeight: 0, overflow: "auto"}}>
              <DocumentTree selection={selected} onSelect={onTreeSelect} treeRef={treeRef} term={term} entries={entries} height={treeHeight} fitRows={narrow} />
            </div>
          </Col>
          {/* A screen tall, so it can be scrolled to before the PDF loads */}
          <Col md={8} ref={setViewerColumn} style={{display: "flex", flexDirection: "column", height: colHeight, minHeight: narrow && fileOpen ? "100vh" : undefined}}>
            <div style={{flex: "1 1 auto", minHeight: 0, overflow: "auto"}}>
              {showFile && <File file={selected} onSelect={onSelect} fitWidth={narrow} />}
              {selected && !selected.isLeaf && <Folder selection={selected} onSelect={onSelect} onUpdate={onUpdate} counter={counter} />}
            </div>
          </Col>
        </Row>
    </Container>
  );
}
