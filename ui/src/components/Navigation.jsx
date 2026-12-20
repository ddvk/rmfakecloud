import React, { useEffect, useState } from "react";
import { Nav, Navbar, Button, NavDropdown, Container } from "react-bootstrap";
import { logout } from "../common/actions";
import { useAuthState } from "../common/useAuthContext";
import { NavLink, useLocation } from "react-router-dom";

const NavigationBar = () => {
  const { state:{user}, dispatch } = useAuthState();
  const location = useLocation();
  // Close the phone menu once a page is chosen
  const [expanded, setExpanded] = useState(false);
  useEffect(() => setExpanded(false), [location.pathname]);

  function handleLogout(e) {
    logout(dispatch);
  }

  function isAdmin() {
    return user && user.Roles && user.Roles[0] === "Admin";
  }
  return (
    <Navbar className="sticky-top" expand="md" expanded={expanded} onToggle={setExpanded}>
      <Container fluid>
        <Navbar.Brand>
          <Nav.Link as={NavLink} to="/">
            rmfakecloud
          </Nav.Link>
        </Navbar.Brand>
        {user && (
          <>
            <Navbar.Toggle />
            <Navbar.Collapse>
              <Nav>
                {" "}
                <Nav.Item>
                  <Nav.Link as={NavLink} to="/documents">
                    Documents
                  </Nav.Link>
                </Nav.Item>
                <Nav.Item>
                  <Nav.Link as={NavLink} to="/integrations">
                    Integrations
                  </Nav.Link>
                </Nav.Item>
                <Nav.Item>
                  <Nav.Link as={NavLink} to="/connect">
                    Connect
                  </Nav.Link>
                </Nav.Item>
                <Nav.Item>
                  <Nav.Link as={NavLink} to="/screenshare">
                    Screen Share
                  </Nav.Link>
                </Nav.Item>
				{ isAdmin() &&

					<Nav.Item>
					  <Nav.Link as={NavLink} to="/admin">
						Admin	
					  </Nav.Link>
					</Nav.Item>
				}
              </Nav>
              <Nav className="ms-auto">
                <NavDropdown id="userMenu" title={user.UserID} align="end">
                  <NavDropdown.Item as={NavLink} to="/profile">Profile</NavDropdown.Item>
                  <NavDropdown.Divider />
                  <NavDropdown.Item as={Button} onClick={handleLogout}>Log out</NavDropdown.Item>
                </NavDropdown>
              </Nav>
            </Navbar.Collapse>
          </>
        )}
      </Container>
    </Navbar>
  );
};

export default NavigationBar;
