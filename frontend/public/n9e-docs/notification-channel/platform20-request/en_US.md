# Platform 2.0 push

Generate a site alert ingest token in GVA and enter it in the channel. Set the full public HTTPS ingest URL, such as `https://gva.example.com/api/site-control/alerts/ingest`.

Save and enable the channel, then select it in a notification rule. The channel sends severity 1 and 2 firing and recovery events. Enable recovery notifications on the alert rule so GVA can merge recoveries with their original incidents. GVA identifies the customer from the site token.
