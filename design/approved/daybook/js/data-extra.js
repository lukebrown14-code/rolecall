/* Records the original demonstration app adds on top of fixtures/redesign-demo, copied word for word
   from design/baseline/demo/main.go so the prototype shows the same facts the baseline shows. */
window.RC_EXTRA = {
  preparation: {
    company: 'Osprey Rail Systems',
    practice: [
      { question: 'How would you tell 40 stations which carriages have seats, within ten seconds?', example: 'The shipment tracking API pushed scans from 40 warehouse sites, and stale data was marked instead of hidden.', evidence: 'Profile, Harbourline Logistics' },
      { question: 'Tell us about helping a team that did not ask for your help.', example: 'Rebuilt a pipeline other teams owned, starting with the one that complained most.', evidence: 'Profile, Harbourline Logistics' },
      { question: 'Have you run an event stream in production?', gap: 'No. Queues daily, but no Kafka. Say so, then explain what carries over.' }
    ],
    ask: ['Who gets called when the seat counts are wrong?', 'What would you like this person to have changed by June?']
  },
  roles: {
    SWE: [{ category: 'Backend', priority: 'primary', titles: ['Backend Engineer', 'Software Engineer', 'API Engineer'], terms: ['backend engineer go', 'python backend'], evidence: 'Shipment tracking API in Go and PostgreSQL.', gaps: 'Event streaming.' }],
    Platform: [{ category: 'Infrastructure', priority: 'primary', titles: ['Platform Engineer', 'Site Reliability Engineer', 'DevOps Engineer'], terms: ['platform engineer terraform'], evidence: '30 services moved to Docker and Terraform.', gaps: 'Production Kubernetes.' }],
    Data: [{ category: 'Data', priority: 'secondary', titles: ['Data Engineer'], terms: ['data engineer python'], evidence: 'Hourly timetable pipeline.', gaps: 'Airflow and warehouse modelling.' }]
  },
  positioning: { SWE: { emphasis: 'Services run in production, and what on-call taught me.', tone: 'Plain and specific.', restrictions: 'Do not claim event streaming.' } },
  /* Simulated: the fixtures hold no earlier drafts, so one is written here to show the feature. */
  versions: { 'Pelican Point Logistics': [{ slot: 'resume', day: '2026-12-07', why: 'Before the last rewrite', text: '# Casey Marlow\n\n## Summary\n\nBackend engineer. An earlier draft, before the port work was moved to the top.\n\n(Simulated earlier version.)' }] },
  client: { name: 'claude-code' },
  /* Simulated: facts the finished app can hold and the fixtures leave out, so each has somewhere to show. */
  details: {
    'Saltbush Labs': { predicted: { interest: 'High', reason: 'Small product team with shared on-call, which you listed as nice to have.' }, visa: 'not offered', found_on: 'https://jobs.example.com/listing/4821' },
    'Copperfield Transit': { predicted: { interest: 'Medium', reason: 'The work suits you. The commute is longer than most you have kept.' }, extension: 'possible' },
    'Fathom & Lead': { posted: '2026-11-01' },
    'Osprey Rail Systems': { visa: 'offered', posted_label: 'Posted 2 days ago', found_on: 'https://jobs.example.com/listing/3377', transferable: ['Marking stale data instead of hiding it', 'Running queues every day'], uncertainty: 'The ad does not say how much of the job is on-call.', earlier_fit: [{ day: '2026-10-25', fit: 'Good', why: 'Written from the short ad, before the full text was saved.' }] }
  }
};
