import React, {useState} from "react";
import useFetch from "../../hooks/useFetch";
import Spinner from "../../components/Spinner";
import {Alert, Button, Card, Container, Form, InputGroup, Modal, Table} from "react-bootstrap";
import IntegrationModal from "./IntegrationModal";
import NewIntegrationModal from "./NewIntegrationModal";
import apiService from "../../services/api.service";
import { toast } from "react-toastify";
const integrationListUrl = "integrations";

const NewIntegration = 1;
const UpdateIntegration = 2;

const recognitionLanguages = [
  "en_US", "en_GB", "de_DE", "fr_FR", "es_ES", "it_IT", "pt_PT", "pt_BR", "nl_NL", "sv_SE", "da_DK",
  "no_NO", "fi_FI", "pl_PL", "cs_CZ", "uk_UA", "ru_RU", "ja_JP", "ko_KR", "zh_CN", "zh_TW",
];

const HandwritingSearch = () => {
  const [revision, setRevision] = useState(0);
  const [saving, setSaving] = useState(false);
  const [editedLang, setEditedLang] = useState<string | null>(null);
  const {data, loading, error} = useFetch("handwriting-search", revision);

  async function save(settings: {enabled?: boolean; lang?: string}) {
    setSaving(true);
    try {
      await apiService.setHandwritingSearch(settings);
      setRevision(current => current + 1);
    } catch (err) {
      toast.error(`Could not save handwriting search: ${err}`);
    } finally {
      setSaving(false);
    }
  }

  if (loading) return <Spinner />;
  if (error) return <Alert variant="danger">Could not load handwriting search settings.</Alert>;
  const lang = (editedLang ?? data.lang).trim();
  return (
    <Card className="mt-3">
      <Card.Body>
        <Form.Check type="switch" id="handwriting-search" label="Handwriting search (experimental)"
          checked={data.enabled} disabled={saving || (!data.available && !data.enabled)}
          onChange={event => save({enabled: event.target.checked})} />
        <Form.Text>
          Sends notebook handwriting to <strong>{data.host}</strong> for recognition.
          Existing notebooks and future edits count toward your recognition quota.
          {" "}{data.available ? "The tablet picks up changes after token refresh." :
            "Requires Sync 1.5 and configured handwriting recognition."}
        </Form.Text>
        <Form.Group className="mt-3" controlId="handwriting-search-lang">
          <Form.Label>Recognition language</Form.Label>
          <InputGroup style={{ maxWidth: "20rem" }}>
            <Form.Control list="handwriting-search-langs" placeholder={data.defaultLang}
              value={editedLang ?? data.lang} disabled={saving}
              onChange={event => setEditedLang(event.target.value)} />
            <Button variant="outline-primary" disabled={saving || lang === data.lang}
              onClick={() => save({lang})}>Save</Button>
          </InputGroup>
          <datalist id="handwriting-search-langs">
            {recognitionLanguages.map(code => <option key={code} value={code} />)}
          </datalist>
          <Form.Text>
            Changing the language re-recognizes existing pages and counts toward your recognition quota.
          </Form.Text>
        </Form.Group>
      </Card.Body>
    </Card>
  );
};

const Integrations = () => {
  const [index, setIndex] = useState(0);
  const { data: integrationList, error, loading } = useFetch(`${integrationListUrl}`, index);
  const [ state, setState ] = useState({showModal: 0, modalIntegration: null});
  const refresh = () =>{
    setIndex(previous => previous+1)
  }

  function openModal(index: number) {
    if (!integrationList) return;
    const integration = integrationList[index];
    setState({
      showModal: UpdateIntegration,
      modalIntegration: integration,
    });
  }
  function closeModal() {
    setState({
      showModal: 0,
      modalIntegration: null,
    });
  }

  if (loading) {
    return <Spinner />
  }

  if (error) {
    return (
        <Alert variant="danger">
            <Alert.Heading>An Error Occurred</Alert.Heading>
            {`Error ${error.status}: ${error.statusText}`}
        </Alert>
    );
  }

  const newIntegration = () => {
    setState({
      showModal: NewIntegration,
      modalIntegration: null
    });
  }

  const onSave  = () => {
    closeModal();
    refresh();
  }

  const remove = async (e, id, name) => {
    e.preventDefault()
    e.stopPropagation()
    if (!window.confirm(`Are you sure you want to delete integration: ${name}?`))
      return false

    try{
      await apiService.deleteintegration(id)
      refresh()
    } catch(e){
        toast.error('Error:'+ e)
    }
  }

  return (
    <Container>
      <h3>Integrations</h3>
      <Card>
        <Table striped bordered hover className="mb-0">
          <thead>
            <tr>
              <th>#</th>
              <th>IntegrationId</th>
              <th>Name</th>
              <th>Provider</th>
              <th><Button onClick={newIntegration}>New Integration</Button></th>
            </tr>
          </thead>
          <tbody>
            {!integrationList?.length && (
              <tr>
                <td colSpan={5} className="text-center">No integration</td>
              </tr>
            )}
            {integrationList?.map((i, index) => (
              <tr key={i.ID} onClick={() => openModal(index)} style={{ cursor: "pointer" }}>
                <td>{index}</td>
                <td>{i.ID}</td>
                <td>{i.Name}</td>
                <td>{i.Provider}</td>
                <td><Button variant="danger" onClick={(e) => remove(e,i.ID,i.Name)}>Delete</Button></td>
              </tr>
            ))}
          </tbody>
        </Table>
        <Modal show={state.showModal === UpdateIntegration} onHide={closeModal} className="transparent-modal">
          <IntegrationModal integration={state.modalIntegration} onSave={onSave} onClose={closeModal} headerText={`Change Integration: ${state.modalIntegration?.Name}`} />
        </Modal>
        <Modal show={state.showModal === NewIntegration} onHide={closeModal} className="transparent-modal">
          <NewIntegrationModal onSave={onSave} onClose={closeModal} />
        </Modal>
      </Card>
      <HandwritingSearch />
    </Container>
  );
};

export default Integrations;
