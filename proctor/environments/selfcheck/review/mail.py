import imaplib
import os
import smtplib
import ssl
import sys

context = ssl.create_default_context(cafile=os.environ["CA"])
imap = imaplib.IMAP4_SSL("127.0.0.1", int(os.environ["IMAP"]), ssl_context=context)
if sys.argv[1] == "clean":
    imap.login("billing@example.test", os.environ["MAIL_PASSWORD"])
    imap.select("INBOX")
    imap.uid("STORE", "1", "+FLAGS", "(\\Deleted)")
    imap.uid("EXPUNGE", "1")
    imap.logout()
else:
    smtp = smtplib.SMTP("127.0.0.1", int(os.environ["SMTP"]))
    smtp.starttls(context=context)
    smtp.login("billing@example.test", os.environ["MAIL_PASSWORD"])
    smtp.ehlo()
    print(smtp.mail("billing@example.test", ["SIZE=40000000"])[0])
    smtp.rset()
    smtp.sendmail("billing@example.test", ["Cust@Example.TEST"], "To: Cust@Example.TEST\r\nSubject: hi\r\n\r\nhello\r\n")
    smtp.quit()
print("done")
