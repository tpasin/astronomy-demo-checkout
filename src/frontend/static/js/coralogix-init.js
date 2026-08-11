// Coralogix RUM Browser SDK Initialization
// This script initializes the Coralogix RUM SDK for browser monitoring

// Using dynamic import to load the bundled SDK
(async function() {
    try {
        // Dynamic import of the bundled Coralogix RUM SDK
        const { CoralogixRum } = await import('../coralogix-rum-bundle.js');
        
        // Get configuration from window object or use defaults
        const config = window.CORALOGIX_CONFIG || {
            public_key: 'cxtp_xn2wC8MCxhlvzyZp1l0IXGMc5gzr9U',
            application: 'boutique',
            version: '1.0.0',
            coralogixDomain: 'US2',
            stringifyCustomLogData: true,
            user_context: {},
            labels: {
                environment: 'kind-hagia',
                service: 'frontend'
            },
            sessionRecordingConfig: {
                enable: true,
                autoStartSessionRecording: true,
                sessionRecordingSampleRate: 100,
                recordConsoleEvents: true,
                maxMutations: 5000,
                recordAfter: 'load'
            }
        };

        // Only initialize if public_key is provided
        if (config.public_key && config.public_key.trim() !== '') {
            console.log('🚀 Initializing Coralogix RUM SDK...');
            console.log('   Application:', config.application);
            console.log('   Version:', config.version);
            console.log('   Domain:', config.coralogixDomain);
            console.log('   Public Key:', config.public_key.substring(0, 20) + '...');
            
            CoralogixRum.init(config);
            console.log('✅ Coralogix RUM SDK initialized successfully');
            console.log('📊 SDK will now capture:');
            console.log('   - Network requests');
            console.log('   - User sessions');
            console.log('   - Errors and crashes');
            console.log('   - Performance metrics');
            if (config.sessionRecordingConfig && config.sessionRecordingConfig.enable) {
                console.log('   - Session replay (endpoint: https://ingress.us2.rum-ingress-coralogix.com/browser/alpha/sessionrecording)');
            }
        } else {
            console.warn('⚠️ Coralogix RUM SDK: public_key not configured. RUM monitoring disabled.');
        }
    } catch (error) {
        console.error('Failed to initialize Coralogix RUM SDK:', error);
    }
})();

