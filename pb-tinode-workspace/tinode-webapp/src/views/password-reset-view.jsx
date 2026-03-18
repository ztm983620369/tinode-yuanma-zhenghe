// A password reset form.
import React from 'react';
import { FormattedMessage, defineMessages, injectIntl } from 'react-intl';

import VisiblePassword from '../widgets/visible-password.jsx';

import HashNavigation from '../lib/navigation.js';

const messages = defineMessages({
  password_reset_email_sent: {
    id: 'password_reset_email_sent',
    defaultMessage: 'A password reset email has been sent.',
    description: 'Notification that the email with password reset instructions has been sent'
  }
});

class PasswordResetView extends React.PureComponent {
  constructor(props) {
    super(props);

    this.state = {
      tel: '',
      email: '',
      password: '',
      sent: false,
      haveCode: false,
      code: ''
    };

    this.handleSubmit = this.handleSubmit.bind(this);
    this.handleEmailChange = this.handleEmailChange.bind(this);
    this.handlePasswordChange = this.handlePasswordChange.bind(this);
    this.handleCodeChange = this.handleCodeChange.bind(this);
    this.handleShowCodeField = this.handleShowCodeField.bind(this);

    // Connection will trigger change by changing the this.props.serverVersion.
    props.tinode.connect()
      .catch(err => {
        this.props.onError(err.message, 'err');
      });
  }

  componentDidMount() {
    const parsed = HashNavigation.parseUrlHash(window.location.hash);
    const newState = {
      token: parsed.params.token,
      scheme: parsed.params.scheme,
      code: parsed.params.code || ''
    }

    this.savedCred = parsed.params.cred;
    if (this.props.reqCredMethod && parsed.params.cred) {
      newState[this.props.reqCredMethod] = this.savedCred;
    }
    this.setState(newState);
  }

  componentDidUpdate(prevProps, prevState) {
    if (prevProps.reqCredMethod != this.props.reqCredMethod && this.props.reqCredMethod) {
      this.setState({[this.props.reqCredMethod]: this.savedCred || ''});
    }
  }

  handleSubmit(e) {
    e.preventDefault();
    if (this.state.token) {
      // Reset using PocketBase reset token.
      this.props.onReset(this.state.password.trim(), {
        scheme: this.state.scheme || 'pb-token',
        secret: this.state.token
      });
    } else {
      // Send a PocketBase password reset email.
      const email = this.state.email.trim();
      this.setState({email: email});
      this.props.onRequest('email', email)
        .then(_ => {
          this.setState({sent: true});
          const msg = messages.password_reset_email_sent;
          if (msg) {
            this.props.onError(this.props.intl.formatMessage(msg), 'info');
          }
        });
    }
  }

  handleEmailChange(e) {
    this.setState({email: e.target.value});
  }

  handlePasswordChange(e) {
    this.setState({password: e.target.value});
  }

  handleCodeChange(e) {
    this.setState({code: e.target.value.replace(/[^\d]/g, '')});
  }

  handleShowCodeField(e) {
    e.preventDefault();
    this.setState({haveCode: true});
  }

  render() {
    const showCredentialInput = !this.state.token;
    const showPasswordInput = !!this.state.token;

    const passwordInput = (<>
        <label className="small gray" htmlFor="new-password">
          <FormattedMessage id="label_new_password"
            defaultMessage="New password"
            description="Label for entering a new password" />
        </label>
        <FormattedMessage id="new_password_placeholder" defaultMessage="Enter new password"
          description="Placeholder for entering new password">{
          (placeholder) => <VisiblePassword
            id="new-password"
            placeholder={placeholder}
            autoComplete="new-password"
            value={this.state.password}
            required={true} autoFocus={true}
            onChange={this.handlePasswordChange} />
        }</FormattedMessage>
      </>);

    const emailInput = (<>
        {this.state.haveCode ?
          null :
          <label htmlFor="inputEmail">
            <FormattedMessage id="label_reset_password"
              defaultMessage="Send a password reset email"
              description="Label for password reset field" />
          </label>
        }
        <FormattedMessage id="credential_email_prompt" defaultMessage="Your registration email"
          description="Placeholder for entering email">{
          (placeholder) => <input type="email" id="inputEmail"
            placeholder={placeholder}
            autoComplete="email"
            value={this.state.email}
            onChange={this.handleEmailChange}
            required autoFocus />
        }</FormattedMessage>
      </>);

    const credentialInput = emailInput;

    return (
      <form id="password-reset-form" onSubmit={this.handleSubmit}>
        {!this.state.sent && showCredentialInput ? credentialInput : null}
        {showPasswordInput ? passwordInput : null}
        <div className="dialog-buttons">
          <button className="primary" type="submit">{
            showPasswordInput ?
              <FormattedMessage id="button_reset" defaultMessage="Reset" description="Button [Reset]" />
            :
              <FormattedMessage id="button_send_request" defaultMessage="Send request"
                description="Button [Send request]" />
          }</button>
        </div>
      </form>
    );
  }
}

export default injectIntl(PasswordResetView);
